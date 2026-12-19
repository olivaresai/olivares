// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package aaa

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p61Sink struct {
	obs []model.Observation
	err error
}

func (s *p61Sink) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

func p61BuildRADIUSPacket(code byte, attrs ...[]byte) []byte {
	total := radiusHeaderLen
	for _, a := range attrs {
		total += len(a)
	}
	pkt := make([]byte, total)
	pkt[0] = code
	pkt[1] = 1
	binary.BigEndian.PutUint16(pkt[2:4], uint16(total))
	off := radiusHeaderLen
	for _, a := range attrs {
		copy(pkt[off:], a)
		off += len(a)
	}
	return pkt
}

func p61RADIUSAttr(typ byte, val []byte) []byte {
	b := make([]byte, 2+len(val))
	b[0] = typ
	b[1] = byte(len(b))
	copy(b[2:], val)
	return b
}

func p61RADIUSUint32Attr(typ byte, v uint32) []byte {
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], v)
	return p61RADIUSAttr(typ, buf[:])
}

func TestDecodeRADIUSAttributesAndEdgeCasesP61(t *testing.T) {
	if _, err := decodeRADIUS(make([]byte, radiusHeaderLen-1)); err == nil {
		t.Fatal("expected error for short RADIUS packet")
	}

	badShortLen := make([]byte, radiusHeaderLen)
	binary.BigEndian.PutUint16(badShortLen[2:4], 10)
	if _, err := decodeRADIUS(badShortLen); err == nil {
		t.Fatal("expected error when declared length < header length")
	}

	badLongLen := make([]byte, radiusHeaderLen)
	binary.BigEndian.PutUint16(badLongLen[2:4], 100)
	if _, err := decodeRADIUS(badLongLen); err == nil {
		t.Fatal("expected error when declared length > packet length")
	}

	pkt := p61BuildRADIUSPacket(
		radiusAccountingReq,
		p61RADIUSAttr(attrUserName, []byte("ops-admin")),
		p61RADIUSAttr(attrUserPassword, []byte("never-read-secret")),
		p61RADIUSAttr(attrNASIdentifier, []byte("core-sw-1")),
		p61RADIUSAttr(attrCallingStation, []byte("aa:bb:cc:dd:ee:ff")),
		p61RADIUSUint32Attr(attrAcctStatusType, acctStop),
		p61RADIUSUint32Attr(attrServiceType, svcNASPromptUser),
		p61RADIUSAttr(attrAcctSessionID, []byte("sess-99")),
		[]byte{attrUserName, 1}, // malformed TLV length < 2; must stop safely
	)
	ev, err := decodeRADIUS(pkt)
	if err != nil {
		t.Fatalf("decodeRADIUS unexpected error: %v", err)
	}
	if ev.user != "ops-admin" || ev.nas != "core-sw-1" || ev.device != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("unexpected decoded fields: %+v", ev)
	}
	if ev.kind != kindAcctStop || !ev.deviceAdmin {
		t.Fatalf("got kind=%q deviceAdmin=%v, want %q/true", ev.kind, ev.deviceAdmin, kindAcctStop)
	}
	if strings.Contains(ev.detail, "never-read-secret") {
		t.Fatalf("User-Password leaked into detail: %q", ev.detail)
	}

	// NAS-IP-Address overrides empty NAS, and subsequent NAS-Identifier does not overwrite it.
	pktIP := p61BuildRADIUSPacket(
		radiusAccessAccept,
		p61RADIUSAttr(attrUserName, []byte("alice")),
		p61RADIUSAttr(attrNASIPAddress, net.IPv4(192, 0, 2, 10).To4()),
		p61RADIUSAttr(attrNASIdentifier, []byte("ignored-id")),
		p61RADIUSUint32Attr(attrServiceType, svcAdministrativeUser),
	)
	evIP, err := decodeRADIUS(pktIP)
	if err != nil {
		t.Fatalf("decodeRADIUS IP packet: %v", err)
	}
	if evIP.nas != "192.0.2.10" || evIP.kind != kindAuthAccept || !evIP.deviceAdmin {
		t.Fatalf("unexpected IP packet decode: %+v", evIP)
	}

	cases := []struct {
		code, status, svc int
		wantKind          string
		wantAdmin         bool
	}{
		{radiusAccessReject, 0, 0, kindAuthReject, false},
		{radiusAccessAccept, 0, svcAdministrativeUser, kindAuthAccept, true},
		{radiusAccountingReq, acctStart, svcNASPromptUser, kindAcctStart, true},
		{radiusAccountingReq, acctInterim, 0, kindAcctInterim, false},
		{radiusAccountingReq, acctOn, 0, kindAcctNASState, false},
		{radiusAccountingReq, acctOff, 0, kindAcctNASState, false},
		{radiusAccountingReq, 99, 0, kindAccounting, false},
		{radiusAccessRequest, 0, 0, kindOther, false},
	}
	for _, tc := range cases {
		k, adm := classifyRADIUS(tc.code, tc.status, tc.svc)
		if k != tc.wantKind || adm != tc.wantAdmin {
			t.Errorf("classifyRADIUS(%d,%d,%d) = (%q,%v), want (%q,%v)", tc.code, tc.status, tc.svc, k, adm, tc.wantKind, tc.wantAdmin)
		}
	}
}

func TestParseRADIUSDetailRecordEdgeCasesP61(t *testing.T) {
	// Missing User-Name must be rejected.
	if _, ok := parseRADIUSDetailRecord("Mon Jan  1 00:00:00 2026", []string{"\tNAS-IP-Address = 192.0.2.1"}); ok {
		t.Fatal("expected false when User-Name is missing")
	}

	// Numeric enum values, NAS-Identifier fallback, malformed lines, and ignored password attrs.
	attrs := []string{
		"\tMalformedLineWithoutEquals",
		"\tUser-Name = \"edge-admin\"",
		"\tNAS-Identifier = \"edge-nas-01\"",
		"\tCalling-Station-Id = \"198.51.100.7\"",
		"\tPacket-Type = 4",
		"\tAcct-Status-Type = 2",
		"\tService-Type = 7",
		"\tPassword = \"secret-pw-1\"",
		"\tCHAP-Password = \"secret-pw-2\"",
	}
	ev, ok := parseRADIUSDetailRecord("Mon Jan  1 00:00:01 2026", attrs)
	if !ok {
		t.Fatal("expected parseRADIUSDetailRecord to succeed")
	}
	if ev.user != "edge-admin" || ev.nas != "edge-nas-01" || ev.device != "198.51.100.7" {
		t.Fatalf("unexpected detail event: %+v", ev)
	}
	if ev.kind != kindAcctStop || !ev.deviceAdmin {
		t.Fatalf("got kind=%q deviceAdmin=%v, want %q/true", ev.kind, ev.deviceAdmin, kindAcctStop)
	}
	if strings.Contains(ev.detail, "secret-pw") {
		t.Fatalf("password leaked into detail: %q", ev.detail)
	}

	// radiusEnum, splitAttr, and unquote helpers.
	if got := radiusEnum(`"not-a-number"`, map[string]int{"Start": acctStart}); got != 0 {
		t.Errorf("radiusEnum unknown = %d, want 0", got)
	}
	if _, _, ok := splitAttr("no-separator"); ok {
		t.Error("splitAttr should fail without ' = '")
	}
	if got := unquote(`  "hello"  `); got != "hello" {
		t.Errorf("unquote = %q, want hello", got)
	}
	if got := unquote(`plain`); got != "plain" {
		t.Errorf("unquote plain = %q, want plain", got)
	}
}

func TestParseTACACSLineAndHelpersP61(t *testing.T) {
	if _, ok := parseTACACSLine("too few fields"); ok {
		t.Fatal("expected false for short line")
	}
	if _, ok := parseTACACSLine("2026-01-01\t192.0.2.1\t\ttty0\t198.51.100.2\tstart"); ok {
		t.Fatal("expected false when user is empty")
	}

	// Space-delimited fallback via looseFields with watchdog flag and AV pairs.
	spaceLine := "2026-01-01T00:00:00Z 192.0.2.5 netops tty1 198.51.100.8 watchdog service=shell priv-lvl=15 cmd=show=running invalidav =nokey"
	ev, ok := parseTACACSLine(spaceLine)
	if !ok {
		t.Fatal("expected space-delimited TACACS line to parse")
	}
	if ev.proto != protoTACACS || ev.user != "netops" || ev.nas != "192.0.2.5" || ev.kind != kindAcctInterim || !ev.deviceAdmin {
		t.Fatalf("unexpected TACACS event: %+v", ev)
	}
	if ev.service != "shell" || ev.privLvl != "15" {
		t.Fatalf("unexpected service/privLvl: %q / %q", ev.service, ev.privLvl)
	}
	if strings.Contains(ev.detail, "show=running") {
		t.Fatalf("raw command leaked into TACACS detail: %q", ev.detail)
	}

	// Unknown flag falls back to kindAccounting and acctFlagValue == 0.
	unkLine := "2026-01-01\t192.0.2.5\tnetops\ttty1\t198.51.100.8\tcustom"
	evUnk, ok := parseTACACSLine(unkLine)
	if !ok || evUnk.kind != kindAccounting {
		t.Fatalf("expected kindAccounting for unknown flag, got ok=%v ev=%+v", ok, evUnk)
	}

	if acctFlagValue("start") != tacacsAcctFlagStart || acctFlagValue("stop") != tacacsAcctFlagStop ||
		acctFlagValue("update") != tacacsAcctFlagWatchdog || acctFlagValue("other") != 0 {
		t.Fatal("unexpected acctFlagValue mapping")
	}
	if k, v, ok := splitAV("a=b=c"); !ok || k != "a" || v != "b=c" {
		t.Fatalf("splitAV('a=b=c') = (%q,%q,%v)", k, v, ok)
	}
	if _, _, ok := splitAV("=val"); ok {
		t.Fatal("splitAV should reject empty key")
	}
}

func TestSourceOpenAndLifecycleP61(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) < 5 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"mode": "invalid-mode"}}); err == nil {
		t.Fatal("expected error for unknown mode")
	}

	// Empty log_path in radius-detail and tacacs modes is a safe no-op.
	for _, mode := range []string{modeRADIUSDetail, modeTACACS} {
		src := New()
		if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"mode": mode}}); err != nil {
			t.Fatalf("Open(%s): %v", mode, err)
		}
		sink := &p61Sink{}
		if err := src.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather(%s) with empty log_path: %v", mode, err)
		}
		if len(sink.obs) != 0 {
			t.Fatalf("expected 0 observations for empty log_path, got %d", len(sink.obs))
		}
		if err := src.Close(context.Background()); err != nil {
			t.Fatalf("Close(%s): %v", mode, err)
		}
	}

	// radius-udp binds loopback ephemeral port and closes cleanly.
	udpSrc := New()
	if err := udpSrc.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":        modeRADIUSUDP,
		"listen_addr": "127.0.0.1:0",
	}}); err != nil {
		t.Fatalf("Open(radius-udp): %v", err)
	}
	if udpSrc.conn == nil {
		t.Fatal("expected non-nil PacketConn after Open(radius-udp)")
	}
	if err := udpSrc.Close(context.Background()); err != nil {
		t.Fatalf("Close(radius-udp): %v", err)
	}

	// gatherUDP with nil conn returns nil.
	nilUDP := &Source{mode: modeRADIUSUDP}
	if err := nilUDP.Gather(context.Background(), &p61Sink{}); err != nil {
		t.Fatalf("gatherUDP with nil conn returned error: %v", err)
	}
}

func TestDeriveAndSinkErrorPropagationP61(t *testing.T) {
	fixed := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }

	rej := s.derive(aaaEvent{proto: protoRADIUS, kind: kindAuthReject, user: "bob", nas: "192.0.2.3", occurred: fixed, detail: "d1"})
	if len(rej) != 1 || rej[0].Kind != "aaa_auth_reject" || rej[0].Severity != model.SeverityMedium {
		t.Fatalf("unexpected reject finding: %+v", rej)
	}

	adm := s.derive(aaaEvent{proto: protoTACACS, kind: kindAcctStart, user: "carol", nas: "192.0.2.4", service: "shell", privLvl: "15", deviceAdmin: true, occurred: fixed, detail: "d2"})
	if len(adm) != 1 || adm[0].Kind != "aaa_device_admin" || !strings.Contains(adm[0].Title, "[service=shell priv-lvl=15]") {
		t.Fatalf("unexpected device-admin finding: %+v", adm)
	}

	if got := s.derive(aaaEvent{proto: protoRADIUS, kind: kindAcctInterim, user: "carol", deviceAdmin: true}); len(got) != 0 {
		t.Fatalf("expected no finding for acct-interim, got %+v", got)
	}

	if got := firstNonEmpty("", "second", "third"); got != "second" {
		t.Errorf("firstNonEmpty = %q, want second", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Errorf("firstNonEmpty empty = %q, want empty", got)
	}

	// Verify sink error propagation during tailRADIUSDetail.
	dir := t.TempDir()
	p := filepath.Join(dir, "detail.log")
	body := "Mon Jan  1 00:00:00 2026\n\tPacket-Type = Access-Reject\n\tUser-Name = \"mallory\"\n\tNAS-IP-Address = 192.0.2.9\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatalf("write detail log: %v", err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":     modeRADIUSDetail,
		"log_path": p,
		"follow":   "false",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	wantErr := errors.New("sink down")
	if err := s.Gather(context.Background(), &p61Sink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("expected sink error %v, got %v", wantErr, err)
	}
}
