// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package aaa

import (
	"encoding/binary"
	"net"
	"strings"
	"testing"
)

type p30RADIUSAttr struct {
	typ byte
	val []byte
}

func p30BuildRADIUSPacket(code byte, attrs []p30RADIUSAttr) []byte {
	var body []byte
	for _, a := range attrs {
		body = append(body, a.typ, byte(len(a.val)+2))
		body = append(body, a.val...)
	}
	total := radiusHeaderLen + len(body)
	pkt := make([]byte, total)
	pkt[0] = code
	pkt[1] = 1 // identifier
	binary.BigEndian.PutUint16(pkt[2:4], uint16(total))
	copy(pkt[radiusHeaderLen:], body)
	return pkt
}

func p30Uint32Attr(typ byte, v uint32) p30RADIUSAttr {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	return p30RADIUSAttr{typ: typ, val: b[:]}
}

func TestDecodeRADIUSP30(t *testing.T) {
	t.Run("short packet error", func(t *testing.T) {
		if _, err := decodeRADIUS([]byte{1, 2, 3}); err == nil {
			t.Fatal("decodeRADIUS on short packet succeeded, want error")
		}
	})

	t.Run("bad declared length error", func(t *testing.T) {
		pkt := make([]byte, radiusHeaderLen)
		pkt[0] = radiusAccessAccept
		binary.BigEndian.PutUint16(pkt[2:4], 10) // < radiusHeaderLen
		if _, err := decodeRADIUS(pkt); err == nil {
			t.Fatal("decodeRADIUS with length < 20 succeeded, want error")
		}
		binary.BigEndian.PutUint16(pkt[2:4], 99) // > len(pkt)
		if _, err := decodeRADIUS(pkt); err == nil {
			t.Fatal("decodeRADIUS with length > packet size succeeded, want error")
		}
	})

	t.Run("access accept admin ignores user password", func(t *testing.T) {
		pkt := p30BuildRADIUSPacket(radiusAccessAccept, []p30RADIUSAttr{
			{typ: attrUserName, val: []byte("netadmin")},
			{typ: attrUserPassword, val: []byte("super-secret-radius-pw")},
			{typ: attrNASIPAddress, val: net.IPv4(10, 0, 1, 5).To4()},
			{typ: attrNASIdentifier, val: []byte("core-sw-01")},
			{typ: attrCallingStation, val: []byte("AA:BB:CC:DD:EE:FF")},
			p30Uint32Attr(attrServiceType, svcAdministrativeUser),
			{typ: attrAcctSessionID, val: []byte("sess-42")},
		})
		ev, err := decodeRADIUS(pkt)
		if err != nil {
			t.Fatalf("decodeRADIUS: %v", err)
		}
		if ev.proto != protoRADIUS || ev.kind != kindAuthAccept || !ev.deviceAdmin {
			t.Fatalf("unexpected event classification: %+v", ev)
		}
		if ev.user != "netadmin" || ev.nas != "10.0.1.5" || ev.device != "AA:BB:CC:DD:EE:FF" {
			t.Errorf("unexpected fields: %+v", ev)
		}
		if strings.Contains(ev.detail, "super-secret-radius-pw") {
			t.Errorf("User-Password leaked into detail: %q", ev.detail)
		}
	})

	t.Run("nas identifier fallback and accounting stop", func(t *testing.T) {
		pkt := p30BuildRADIUSPacket(radiusAccountingReq, []p30RADIUSAttr{
			{typ: attrUserName, val: []byte("ops")},
			{typ: attrNASIdentifier, val: []byte("edge-router-2")},
			p30Uint32Attr(attrAcctStatusType, acctStop),
		})
		ev, err := decodeRADIUS(pkt)
		if err != nil {
			t.Fatalf("decodeRADIUS: %v", err)
		}
		if ev.kind != kindAcctStop || ev.nas != "edge-router-2" || ev.deviceAdmin {
			t.Fatalf("unexpected event: %+v", ev)
		}
	})

	t.Run("malformed TLV stops safely without panic", func(t *testing.T) {
		pkt := p30BuildRADIUSPacket(radiusAccessReject, []p30RADIUSAttr{
			{typ: attrUserName, val: []byte("alice")},
		})
		// Append a truncated/invalid TLV (alen=1) and update header length.
		pkt = append(pkt, attrCallingStation, 1, 0x00)
		binary.BigEndian.PutUint16(pkt[2:4], uint16(len(pkt)))
		ev, err := decodeRADIUS(pkt)
		if err != nil {
			t.Fatalf("decodeRADIUS: %v", err)
		}
		if ev.kind != kindAuthReject || ev.user != "alice" {
			t.Fatalf("unexpected event: %+v", ev)
		}
	})
}

func TestClassifyRADIUSP30(t *testing.T) {
	cases := []struct {
		code      int
		status    int
		svc       int
		wantKind  string
		wantAdmin bool
	}{
		{radiusAccessReject, 0, 0, kindAuthReject, false},
		{radiusAccessAccept, 0, svcNASPromptUser, kindAuthAccept, true},
		{radiusAccountingReq, acctStart, svcAdministrativeUser, kindAcctStart, true},
		{radiusAccountingReq, acctStop, 0, kindAcctStop, false},
		{radiusAccountingReq, acctInterim, 0, kindAcctInterim, false},
		{radiusAccountingReq, acctOn, 0, kindAcctNASState, false},
		{radiusAccountingReq, acctOff, 0, kindAcctNASState, false},
		{radiusAccountingReq, 99, 0, kindAccounting, false},
		{radiusAccessRequest, 0, 0, kindOther, false},
	}

	for _, tc := range cases {
		kind, admin := classifyRADIUS(tc.code, tc.status, tc.svc)
		if kind != tc.wantKind || admin != tc.wantAdmin {
			t.Errorf("classifyRADIUS(%d,%d,%d) = (%q,%v), want (%q,%v)",
				tc.code, tc.status, tc.svc, kind, admin, tc.wantKind, tc.wantAdmin)
		}
	}
}

func TestParseRADIUSDetailRecordP30(t *testing.T) {
	t.Run("accounting start with admin service and ignored passwords", func(t *testing.T) {
		ev, ok := parseRADIUSDetailRecord("Mon Jun 15 10:00:00 2026", []string{
			"\tUser-Name = \"bob\"",
			"\tUser-Password = \"never-read-1\"",
			"\tPassword = \"never-read-2\"",
			"\tCHAP-Password = \"never-read-3\"",
			"\tNAS-IP-Address = 192.0.2.10",
			"\tCalling-Station-Id = \"11:22:33:44:55:66\"",
			"\tAcct-Status-Type = Start",
			"\tService-Type = Administrative-User",
			"\tmalformed line without separator",
		})
		if !ok {
			t.Fatal("parseRADIUSDetailRecord returned ok=false")
		}
		if ev.kind != kindAcctStart || !ev.deviceAdmin || ev.user != "bob" || ev.nas != "192.0.2.10" {
			t.Fatalf("unexpected event: %+v", ev)
		}
		for _, secret := range []string{"never-read-1", "never-read-2", "never-read-3"} {
			if strings.Contains(ev.detail, secret) {
				t.Errorf("credential %q leaked into detail: %q", secret, ev.detail)
			}
		}
	})

	t.Run("explicit Access-Reject with numeric enum and NAS-Identifier fallback", func(t *testing.T) {
		ev, ok := parseRADIUSDetailRecord("Mon Jun 15 10:01:00 2026", []string{
			"\tUser-Name = \"carol\"",
			"\tNAS-Identifier = \"wifi-ap-3\"",
			"\tPacket-Type = Access-Reject",
			"\tService-Type = 7",
		})
		if !ok {
			t.Fatal("parseRADIUSDetailRecord returned ok=false")
		}
		if ev.kind != kindAuthReject || !ev.deviceAdmin || ev.nas != "wifi-ap-3" {
			t.Fatalf("unexpected event: %+v", ev)
		}
	})

	t.Run("missing user rejected", func(t *testing.T) {
		if _, ok := parseRADIUSDetailRecord("hdr", []string{"\tNAS-IP-Address = 10.0.0.1"}); ok {
			t.Error("expected ok=false when User-Name is absent")
		}
	})
}

func TestParseTACACSLineP30(t *testing.T) {
	t.Run("tab delimited stop with sensitive command hashed", func(t *testing.T) {
		line := "2026-06-15T10:00:00Z\t10.20.30.40\tdave\ttty0\t198.51.100.2\tstop\tservice=shell\tpriv-lvl=15\tcmd=enable secret 0 TopSecretPass"
		ev, ok := parseTACACSLine(line)
		if !ok {
			t.Fatal("parseTACACSLine returned ok=false")
		}
		if ev.proto != protoTACACS || ev.kind != kindAcctStop || !ev.deviceAdmin {
			t.Fatalf("unexpected event: %+v", ev)
		}
		if ev.user != "dave" || ev.nas != "10.20.30.40" || ev.device != "198.51.100.2" || ev.service != "shell" || ev.privLvl != "15" {
			t.Errorf("unexpected parsed fields: %+v", ev)
		}
		if strings.Contains(ev.detail, "TopSecretPass") || strings.Contains(ev.detail, "enable secret") {
			t.Errorf("raw command leaked into detail: %q", ev.detail)
		}
		if !strings.Contains(ev.detail, "flag=0x04(stop)") {
			t.Errorf("expected RFC 8907 stop flag in detail: %q", ev.detail)
		}
	})

	t.Run("space delimited fallback and flags", func(t *testing.T) {
		cases := []struct {
			flag     string
			wantKind string
			wantHex  int
		}{
			{"start", kindAcctStart, tacacsAcctFlagStart},
			{"stop", kindAcctStop, tacacsAcctFlagStop},
			{"update", kindAcctInterim, tacacsAcctFlagWatchdog},
			{"watchdog", kindAcctInterim, tacacsAcctFlagWatchdog},
			{"custom", kindAccounting, 0},
		}
		for _, tc := range cases {
			line := "2026-06-15 10.0.0.1 eve tty1 198.51.100.9 " + tc.flag + " service=ppp"
			ev, ok := parseTACACSLine(line)
			if !ok {
				t.Fatalf("parseTACACSLine(%q) failed", tc.flag)
			}
			if ev.kind != tc.wantKind {
				t.Errorf("flag %q: kind = %q, want %q", tc.flag, ev.kind, tc.wantKind)
			}
			if got := acctFlagValue(tc.flag); got != tc.wantHex {
				t.Errorf("acctFlagValue(%q) = 0x%02x, want 0x%02x", tc.flag, got, tc.wantHex)
			}
		}
	})

	t.Run("malformed and empty user lines rejected", func(t *testing.T) {
		if _, ok := parseTACACSLine("too few fields"); ok {
			t.Error("expected ok=false for short line")
		}
		if _, ok := parseTACACSLine("2026\t10.0.0.1\t\ttty0\t1.2.3.4\tstart"); ok {
			t.Error("expected ok=false for empty user")
		}
	})

	t.Run("helpers", func(t *testing.T) {
		if k, v, ok := splitAV("priv-lvl=15"); !ok || k != "priv-lvl" || v != "15" {
			t.Errorf("splitAV valid = (%q,%q,%v)", k, v, ok)
		}
		if _, _, ok := splitAV("=novalue"); ok {
			t.Error("splitAV leading '=' should be false")
		}
		if _, _, ok := splitAV("nosep"); ok {
			t.Error("splitAV without '=' should be false")
		}
		if got := radiusEnum("42", map[string]int{}); got != 42 {
			t.Errorf("radiusEnum numeric = %d, want 42", got)
		}
		if got := radiusEnum("unknown", map[string]int{}); got != 0 {
			t.Errorf("radiusEnum unknown = %d, want 0", got)
		}
		if got := unquote(`"quoted"`); got != "quoted" {
			t.Errorf("unquote = %q, want quoted", got)
		}
		if _, _, ok := splitAttr("no-equals"); ok {
			t.Error("splitAttr without ' = ' should be false")
		}
	})
}
