// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package aaa

import (
	"encoding/binary"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func buildRADIUSPacket(code byte, declaredLen uint16, attrs []byte) []byte {
	pkt := make([]byte, radiusHeaderLen)
	pkt[0] = code
	pkt[1] = 1
	binary.BigEndian.PutUint16(pkt[2:4], declaredLen)
	return append(pkt, attrs...)
}

func TestDecodeRADIUSCoverage(t *testing.T) {
	t.Run("short_packet_errors", func(t *testing.T) {
		if _, err := decodeRADIUS(make([]byte, radiusHeaderLen-1)); err == nil {
			t.Fatal("expected error for short packet")
		}
	})

	t.Run("declared_length_below_header_errors", func(t *testing.T) {
		pkt := buildRADIUSPacket(radiusAccountingReq, 10, nil)
		if _, err := decodeRADIUS(pkt); err == nil {
			t.Fatal("expected error for declared length < 20")
		}
	})

	t.Run("declared_length_exceeds_packet_errors", func(t *testing.T) {
		pkt := buildRADIUSPacket(radiusAccountingReq, radiusHeaderLen+10, nil)
		if _, err := decodeRADIUS(pkt); err == nil {
			t.Fatal("expected error for declared length > len(pkt)")
		}
	})

	t.Run("nas_ip_precedence_calling_station_and_session", func(t *testing.T) {
		var attrs []byte
		attrs = append(attrs, tlv(attrUserName, []byte("ops-admin"))...)
		attrs = append(attrs, tlv(attrNASIPAddress, []byte{10, 20, 30, 40})...)
		attrs = append(attrs, tlv(attrNASIdentifier, []byte("ignored-id"))...)
		attrs = append(attrs, tlv(attrCallingStation, []byte("aa:bb:cc:dd:ee:ff"))...)
		attrs = append(attrs, tlv(attrAcctSessionID, []byte("sess-99"))...)
		attrs = append(attrs, tlv(attrAcctStatusType, u32(acctInterim))...)
		attrs = append(attrs, tlv(attrServiceType, u32(svcAdministrativeUser))...)
		pkt := buildRADIUSPacket(radiusAccountingReq, uint16(radiusHeaderLen+len(attrs)), attrs)

		ev, err := decodeRADIUS(pkt)
		if err != nil {
			t.Fatalf("decodeRADIUS: %v", err)
		}
		if ev.user != "ops-admin" || ev.nas != "10.20.30.40" || ev.device != "aa:bb:cc:dd:ee:ff" {
			t.Fatalf("unexpected decoded fields: %+v", ev)
		}
		if ev.kind != kindAcctInterim || !ev.deviceAdmin {
			t.Fatalf("unexpected classification: kind=%q deviceAdmin=%v", ev.kind, ev.deviceAdmin)
		}
		if !strings.Contains(ev.detail, "sess=sess-99") {
			t.Fatalf("detail missing session id: %s", ev.detail)
		}
	})

	t.Run("nas_identifier_fallback_and_malformed_tlv_stops_safely", func(t *testing.T) {
		var attrs []byte
		attrs = append(attrs, tlv(attrUserName, []byte("alice"))...)
		attrs = append(attrs, tlv(attrNASIdentifier, []byte("core-sw-01"))...)
		// Malformed TLV with length 1 (< 2) terminates TLV loop cleanly.
		attrs = append(attrs, attrCallingStation, 1)
		pkt := buildRADIUSPacket(radiusAccessAccept, uint16(radiusHeaderLen+len(attrs)), attrs)

		ev, err := decodeRADIUS(pkt)
		if err != nil {
			t.Fatalf("decodeRADIUS: %v", err)
		}
		if ev.user != "alice" || ev.nas != "core-sw-01" || ev.kind != kindAuthAccept {
			t.Fatalf("unexpected decoded event: %+v", ev)
		}
	})
}

func TestClassifyRADIUSCoverage(t *testing.T) {
	tests := []struct {
		name      string
		code      int
		status    int
		service   int
		wantKind  string
		wantAdmin bool
	}{
		{name: "access_reject_non_admin", code: radiusAccessReject, wantKind: kindAuthReject, wantAdmin: false},
		{name: "access_accept_admin", code: radiusAccessAccept, service: svcAdministrativeUser, wantKind: kindAuthAccept, wantAdmin: true},
		{name: "acct_start_nas_prompt", code: radiusAccountingReq, status: acctStart, service: svcNASPromptUser, wantKind: kindAcctStart, wantAdmin: true},
		{name: "acct_stop", code: radiusAccountingReq, status: acctStop, wantKind: kindAcctStop, wantAdmin: false},
		{name: "acct_interim", code: radiusAccountingReq, status: acctInterim, wantKind: kindAcctInterim, wantAdmin: false},
		{name: "acct_on", code: radiusAccountingReq, status: acctOn, wantKind: kindAcctNASState, wantAdmin: false},
		{name: "acct_off", code: radiusAccountingReq, status: acctOff, wantKind: kindAcctNASState, wantAdmin: false},
		{name: "acct_unknown_status", code: radiusAccountingReq, status: 99, wantKind: kindAccounting, wantAdmin: false},
		{name: "unknown_packet_code", code: 255, wantKind: kindOther, wantAdmin: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			kind, admin := classifyRADIUS(tc.code, tc.status, tc.service)
			if kind != tc.wantKind || admin != tc.wantAdmin {
				t.Errorf("classifyRADIUS(%d,%d,%d) = (%q,%v), want (%q,%v)",
					tc.code, tc.status, tc.service, kind, admin, tc.wantKind, tc.wantAdmin)
			}
		})
	}
}

func TestParseRADIUSDetailRecordCoverage(t *testing.T) {
	t.Run("numeric_enums_and_nas_identifier_fallback", func(t *testing.T) {
		attrs := []string{
			"\tmalformed line without separator",
			"\tUser-Name = \"netops\"",
			"\tNAS-Identifier = \"edge-rtr-2\"",
			"\tCalling-Station-Id = \"192.0.2.15\"",
			"\tAcct-Status-Type = 2",
			"\tService-Type = 7",
			"\tPassword = \"do-not-read\"",
			"\tCHAP-Password = \"also-do-not-read\"",
		}
		ev, ok := parseRADIUSDetailRecord("Mon Jun 15 10:00:00 2026", attrs)
		if !ok {
			t.Fatal("parseRADIUSDetailRecord() ok = false, want true")
		}
		if ev.user != "netops" || ev.nas != "edge-rtr-2" || ev.device != "192.0.2.15" {
			t.Fatalf("unexpected event fields: %+v", ev)
		}
		if ev.kind != kindAcctStop || !ev.deviceAdmin {
			t.Fatalf("unexpected classification: kind=%q admin=%v", ev.kind, ev.deviceAdmin)
		}
		if strings.Contains(ev.detail, "do-not-read") {
			t.Fatalf("password leaked into detail: %s", ev.detail)
		}
	})

	t.Run("missing_user_returns_false", func(t *testing.T) {
		if _, ok := parseRADIUSDetailRecord("header", []string{"\tNAS-IP-Address = 10.0.0.1"}); ok {
			t.Fatal("expected ok=false when User-Name is missing")
		}
	})
}

func TestRADIUSHelpersCoverage(t *testing.T) {
	names := map[string]int{"Start": acctStart, "Stop": acctStop}
	if got := radiusEnum(`"Start"`, names); got != acctStart {
		t.Errorf("radiusEnum(named) = %d, want %d", got, acctStart)
	}
	if got := radiusEnum("3", names); got != 3 {
		t.Errorf("radiusEnum(numeric) = %d, want 3", got)
	}
	if got := radiusEnum("unknown", names); got != 0 {
		t.Errorf("radiusEnum(unknown) = %d, want 0", got)
	}

	if k, v, ok := splitAttr("  User-Name = \"bob\"  "); !ok || k != "User-Name" || v != "\"bob\"" {
		t.Errorf("splitAttr(valid) = (%q, %q, %v)", k, v, ok)
	}
	if _, _, ok := splitAttr("no-equals-here"); ok {
		t.Error("splitAttr(invalid) = ok, want false")
	}

	if got := unquote(`"quoted"`); got != "quoted" {
		t.Errorf("unquote(quoted) = %q, want quoted", got)
	}
	if got := unquote("plain"); got != "plain" {
		t.Errorf("unquote(plain) = %q, want plain", got)
	}
}

func TestTACACSCoverage(t *testing.T) {
	flagTests := []struct {
		flag string
		want int
	}{
		{flag: "start", want: tacacsAcctFlagStart},
		{flag: "stop", want: tacacsAcctFlagStop},
		{flag: "update", want: tacacsAcctFlagWatchdog},
		{flag: "watchdog", want: tacacsAcctFlagWatchdog},
		{flag: "other", want: 0},
	}
	for _, tc := range flagTests {
		if got := acctFlagValue(tc.flag); got != tc.want {
			t.Errorf("acctFlagValue(%q) = 0x%02x, want 0x%02x", tc.flag, got, tc.want)
		}
	}

	lineTests := []struct {
		name     string
		line     string
		wantOK   bool
		wantKind string
		wantUser string
	}{
		{name: "too_few_fields", line: "only\tthree\tfields", wantOK: false},
		{name: "empty_user_rejected", line: "2026-06-15\t10.0.0.1\t\ttty0\t192.0.2.1\tstart", wantOK: false},
		{name: "tab_start", line: "2026-06-15\t10.0.0.1\tadmin1\ttty0\t192.0.2.1\tstart\tservice=shell\tpriv-lvl=15", wantOK: true, wantKind: kindAcctStart, wantUser: "admin1"},
		{name: "tab_watchdog", line: "2026-06-15\t10.0.0.1\tadmin2\ttty0\t192.0.2.2\twatchdog\tservice=shell", wantOK: true, wantKind: kindAcctInterim, wantUser: "admin2"},
		{name: "tab_unknown_flag", line: "2026-06-15\t10.0.0.1\tadmin3\ttty0\t192.0.2.3\tcustom", wantOK: true, wantKind: kindAccounting, wantUser: "admin3"},
		{name: "space_delimited_fallback", line: "2026-06-15T12:00:00Z 10.0.0.9 admin4 vty0 192.0.2.4 stop service=shell priv-lvl=15", wantOK: true, wantKind: kindAcctStop, wantUser: "admin4"},
	}
	for _, tc := range lineTests {
		t.Run(tc.name, func(t *testing.T) {
			ev, ok := parseTACACSLine(tc.line)
			if ok != tc.wantOK {
				t.Fatalf("parseTACACSLine() ok = %v, want %v (ev=%+v)", ok, tc.wantOK, ev)
			}
			if !tc.wantOK {
				return
			}
			if ev.kind != tc.wantKind || ev.user != tc.wantUser || !ev.deviceAdmin || ev.proto != protoTACACS {
				t.Errorf("parseTACACSLine() = %+v, want kind=%q user=%q", ev, tc.wantKind, tc.wantUser)
			}
		})
	}

	if k, v, ok := splitAV("cmd=show running-config"); !ok || k != "cmd" || v != "show running-config" {
		t.Errorf("splitAV(valid) = (%q, %q, %v)", k, v, ok)
	}
	if _, _, ok := splitAV("=leading"); ok {
		t.Error("splitAV(=leading) = ok, want false")
	}
	if _, _, ok := splitAV("noequals"); ok {
		t.Error("splitAV(noequals) = ok, want false")
	}
}

func TestDeriveAndHelpersCoverage(t *testing.T) {
	if got := firstNonEmpty("", "second", "third"); got != "second" {
		t.Errorf("firstNonEmpty = %q, want second", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Errorf("firstNonEmpty(empty) = %q, want empty", got)
	}

	s := New()
	ts := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	adminWithMeta := s.derive(aaaEvent{
		proto: protoTACACS, kind: kindAcctStart, user: "netadmin", nas: "10.0.0.1",
		deviceAdmin: true, service: "shell", privLvl: "15", occurred: ts, detail: "d1",
	})
	if len(adminWithMeta) != 1 || !strings.Contains(adminWithMeta[0].Title, "[service=shell priv-lvl=15]") {
		t.Fatalf("expected service/priv-lvl suffix in title, got %+v", adminWithMeta)
	}

	adminAuthAccept := s.derive(aaaEvent{
		proto: protoRADIUS, kind: kindAuthAccept, user: "radadmin", nas: "10.0.0.2",
		deviceAdmin: true, occurred: ts, detail: "d2",
	})
	if len(adminAuthAccept) != 1 || adminAuthAccept[0].Severity != model.SeverityInfo || strings.Contains(adminAuthAccept[0].Title, "[service=") {
		t.Fatalf("unexpected admin auth-accept finding: %+v", adminAuthAccept)
	}

	nonAdmin := s.derive(aaaEvent{
		proto: protoRADIUS, kind: kindAcctInterim, user: "user1", deviceAdmin: false, occurred: ts,
	})
	if len(nonAdmin) != 0 {
		t.Fatalf("non-admin interim accounting should yield 0 findings, got %+v", nonAdmin)
	}
}
