// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kerberos

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestParseEtypeAndLabelCoverage(t *testing.T) {
	tests := []struct {
		input     string
		wantNum   int
		wantName  string
		wantWeak  bool
		wantKnown bool
		wantLabel string
	}{
		{"0x1", etypeDESCRC, "des-cbc-crc", true, true, "des-cbc-crc"},
		{"3", etypeDESMD5, "des-cbc-md5", true, true, "des-cbc-md5"},
		{"0x11", etypeAES128, "aes128-cts-hmac-sha1-96", false, true, "aes128-cts-hmac-sha1-96"},
		{"18", etypeAES256, "aes256-cts-hmac-sha1-96", false, true, "aes256-cts-hmac-sha1-96"},
		{"0x17", etypeRC4, "rc4-hmac", true, true, "rc4-hmac"},
		{"24", etypeRC4Exp, "rc4-hmac-exp", true, true, "rc4-hmac-exp"},
		{"0x99", 0x99, "", false, false, "etype-153"},
		{"", 0, "", false, false, "etype-0"},
		{"not-a-number", 0, "", false, false, "etype-0"},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got := parseEtype(tc.input)
			if got.num != tc.wantNum || got.name != tc.wantName || got.weak != tc.wantWeak || got.known != tc.wantKnown {
				t.Errorf("parseEtype(%q) = %+v, want num=%d name=%q weak=%v known=%v",
					tc.input, got, tc.wantNum, tc.wantName, tc.wantWeak, tc.wantKnown)
			}
			if lbl := got.label(); lbl != tc.wantLabel {
				t.Errorf("label() = %q, want %q", lbl, tc.wantLabel)
			}
		})
	}
}

func TestWeakestEtypeCoverage(t *testing.T) {
	tests := []struct {
		name     string
		etypes   []int
		wantNum  int
		wantName string
	}{
		{"empty", nil, 0, ""},
		{"only strong AES", []int{etypeAES256, etypeAES128}, 0, ""},
		{"RC4 prioritized over DES", []int{etypeDESCRC, etypeRC4, etypeAES256}, etypeRC4, "rc4-hmac"},
		{"RC4Exp prioritized over DES", []int{etypeDESMD5, etypeRC4Exp}, etypeRC4Exp, "rc4-hmac-exp"},
		{"DESMD5 prioritized over DESCRC", []int{etypeDESCRC, etypeDESMD5}, etypeDESMD5, "des-cbc-md5"},
		{"DESCRC alone", []int{etypeAES128, etypeDESCRC}, etypeDESCRC, "des-cbc-crc"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			num, name := weakestEtype(tc.etypes)
			if num != tc.wantNum || name != tc.wantName {
				t.Errorf("weakestEtype(%v) = (%d, %q), want (%d, %q)", tc.etypes, num, name, tc.wantNum, tc.wantName)
			}
		})
	}
}

func TestPrincipalAndStatusHelpersCoverage(t *testing.T) {
	machineTests := []struct {
		svc  string
		want bool
	}{
		{"WIN-SQL$", true},
		{"WIN-SQL$@CORP.LOCAL", true},
		{"svc_mssql", false},
		{"svc_mssql@CORP.LOCAL", false},
		{"", false},
	}
	for _, tc := range machineTests {
		if got := isMachinePrincipal(tc.svc); got != tc.want {
			t.Errorf("isMachinePrincipal(%q) = %v, want %v", tc.svc, got, tc.want)
		}
	}

	svcTests := []struct {
		svc  string
		want string
	}{
		{"MSSQLSvc/db.corp:1433@CORP.LOCAL", "MSSQLSvc"},
		{"HTTP/web.corp", "HTTP"},
		{"svc_app@CORP.LOCAL", "svc_app"},
		{"svc_plain", "svc_plain"},
		{"", ""},
	}
	for _, tc := range svcTests {
		if got := serviceAccount(tc.svc); got != tc.want {
			t.Errorf("serviceAccount(%q) = %q, want %q", tc.svc, got, tc.want)
		}
	}

	statusTests := []struct {
		status string
		want   bool
	}{
		{"", true},
		{"0", true},
		{"0x0", true},
		{"0X00000000", true},
		{" 0x0 ", true},
		{"0x6", false},
		{"0x18", false},
	}
	for _, tc := range statusTests {
		if got := succeeded(tc.status); got != tc.want {
			t.Errorf("succeeded(%q) = %v, want %v", tc.status, got, tc.want)
		}
	}

	eventNameTests := []struct {
		eid  int
		want string
	}{
		{eventTGT, "TGT (AS-REQ)"},
		{eventTGS, "TGS-REQ"},
		{9999, "kerberos"},
	}
	for _, tc := range eventNameTests {
		if got := eventName(tc.eid); got != tc.want {
			t.Errorf("eventName(%d) = %q, want %q", tc.eid, got, tc.want)
		}
	}
}

func TestMITParsingHelpersCoverage(t *testing.T) {
	t.Run("mitEtypes", func(t *testing.T) {
		got := mitEtypes("TGS_REQ (3 etypes {23 18 17}) 10.0.0.1")
		if len(got) != 3 || got[0] != 23 || got[1] != 18 || got[2] != 17 {
			t.Fatalf("mitEtypes = %v, want [23 18 17]", got)
		}
		if got := mitEtypes("no etypes here"); got != nil {
			t.Fatalf("mitEtypes(missing) = %v, want nil", got)
		}
		if got := mitEtypes("etypes {23 18"); got != nil {
			t.Fatalf("mitEtypes(unclosed) = %v, want nil", got)
		}
	})

	t.Run("mitTicketEtype", func(t *testing.T) {
		tests := []struct {
			line     string
			wantNum  int
			wantName string
		}{
			{"etypes {rep=18 tkt=23 ses=18}", etypeRC4, "rc4-hmac"},
			{"etypes {rep=18 tkt=18 ses=18}", etypeAES256, ""},
			{"etypes {rep=18 tkt=bad ses=18}", 0, ""},
			{"no ticket field", 0, ""},
		}
		for _, tc := range tests {
			num, name := mitTicketEtype(tc.line)
			if num != tc.wantNum || name != tc.wantName {
				t.Errorf("mitTicketEtype(%q) = (%d, %q), want (%d, %q)", tc.line, num, name, tc.wantNum, tc.wantName)
			}
		}
	})

	t.Run("mitFieldAfterAndBefore", func(t *testing.T) {
		line := "ISSUE: alice@CORP for svc_db@CORP, extra"
		if got := mitFieldAfter(line, " for "); got != "svc_db@CORP" {
			t.Errorf("mitFieldAfter = %q, want svc_db@CORP", got)
		}
		if got := mitFieldBefore(line, " for "); got != "alice@CORP" {
			t.Errorf("mitFieldBefore = %q, want alice@CORP", got)
		}
		if got := mitFieldAfter("no marker", " for "); got != "" {
			t.Errorf("mitFieldAfter(missing) = %q, want empty", got)
		}
		if got := mitFieldBefore(" for svc", " for "); got != "" {
			t.Errorf("mitFieldBefore(empty prefix) = %q, want empty", got)
		}
	})

	t.Run("mitClient", func(t *testing.T) {
		tests := []struct {
			line string
			want string
		}{
			{"TGS_REQ (2 etypes {23 18}) 192.0.2.10: ISSUE", "192.0.2.10"},
			{"TGS_REQ (2 etypes {23 18}) 2001:db8::1: ISSUE", "2001:db8::1"},
			{"TGS_REQ (2 etypes {23 18}) notanip ISSUE", ""},
			{"no parens", ""},
		}
		for _, tc := range tests {
			if got := mitClient(tc.line); got != tc.want {
				t.Errorf("mitClient(%q) = %q, want %q", tc.line, got, tc.want)
			}
		}
	})
}

func TestWinEventAndMITEdgeCasesCoverage(t *testing.T) {
	fixed := time.Date(2026, 8, 1, 15, 30, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }

	t.Run("descriptor and close", func(t *testing.T) {
		d := s.Descriptor()
		if d.Name != Name || d.Type != sdk.TypeSource || len(d.ConfigFields) != 3 {
			t.Fatalf("unexpected descriptor: %+v", d)
		}
		if err := s.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("parseWinEventLine errors and non-kerberos events", func(t *testing.T) {
		if _, err := s.parseWinEventLine([]byte("{invalid")); err == nil {
			t.Fatal("expected error for malformed JSON")
		}
		findings, err := s.parseWinEventLine([]byte(`{"EventID":4624,"EventData":{"TargetUserName":"alice"}}`))
		if err != nil || len(findings) != 0 {
			t.Fatalf("non-kerberos event = (%+v, %v), want empty nil", findings, err)
		}
	})

	t.Run("parseWinEventLine timestamp parsing and fallback", func(t *testing.T) {
		wantTS := time.Date(2026, 7, 10, 9, 0, 0, 0, time.UTC)
		findings, err := s.parseWinEventLine([]byte(`{"event_id":4769,"service_name":"MSSQLSvc/db:1433@CORP","account":"bob","etype":"23","timestamp":"2026-07-10T09:00:00Z"}`))
		if err != nil || len(findings) != 1 {
			t.Fatalf("findings = (%+v, %v), want 1", findings, err)
		}
		if !findings[0].OccurredAt.Equal(wantTS) {
			t.Errorf("OccurredAt = %v, want %v", findings[0].OccurredAt, wantTS)
		}
		if findings[0].SubjectRef != "MSSQLSvc" {
			t.Errorf("SubjectRef = %q, want MSSQLSvc", findings[0].SubjectRef)
		}

		// Invalid timestamp falls back to clock().
		fallback, err := s.parseWinEventLine([]byte(`{"event_id":4769,"service":"svc_api","etype":"23","time":"not-a-time"}`))
		if err != nil || len(fallback) != 1 || !fallback[0].OccurredAt.Equal(fixed) {
			t.Fatalf("fallback timestamp = (%+v, %v), want %v", fallback, err, fixed)
		}
	})

	t.Run("parseMITLine AS_REQ and fallback requested etypes", func(t *testing.T) {
		// Unrelated line ignored.
		findings, err := s.parseMITLine([]byte("Jun 06 12:00:00 kdc krb5kdc[42](info): starting up"))
		if err != nil || len(findings) != 0 {
			t.Fatalf("unrelated MIT line = (%+v, %v), want empty", findings, err)
		}
		// AS_REQ without tkt= falls back to weakest requested etype (23).
		line := `Jun 06 12:00:00 kdc krb5kdc[42](info): AS_REQ (2 etypes {23 18}) 10.0.0.5: ISSUE: alice@CORP for krbtgt/CORP@CORP`
		findings, err = s.parseMITLine([]byte(line))
		if err != nil || len(findings) != 1 {
			t.Fatalf("MIT AS_REQ = (%+v, %v), want 1", findings, err)
		}
		if findings[0].Kind != "weak_kerberos_cipher" || findings[0].Severity != model.SeverityMedium {
			t.Errorf("MIT AS_REQ finding = (%s, %s), want (weak_kerberos_cipher, medium)", findings[0].Kind, findings[0].Severity)
		}
	})

	t.Run("flatten and jsonScalar", func(t *testing.T) {
		raw := map[string]json.RawMessage{
			"EventID": json.RawMessage(`4769`),
			"data":    json.RawMessage(`{"ServiceName":"svc_x","Count":5}`),
		}
		flat := flatten(raw)
		if flat["eventid"] != "4769" || flat["servicename"] != "svc_x" || flat["count"] != "5" {
			t.Fatalf("flatten = %+v", flat)
		}
		if got := pick(flat, "missing", "servicename", "eventid"); got != "svc_x" {
			t.Errorf("pick = %q, want svc_x", got)
		}
		if got := pick(flat, "none"); got != "" {
			t.Errorf("pick(missing) = %q, want empty", got)
		}
	})
}
