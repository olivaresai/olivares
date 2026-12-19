// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kerberos

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type errSinkP57 struct {
	err error
}

func (e errSinkP57) Emit(_ context.Context, _ model.Observation) error {
	return e.err
}

func TestDescriptorOpenAndCloseP57(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if len(desc.ConfigFields) != 3 {
		t.Fatalf("config fields = %d, want 3", len(desc.ConfigFields))
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"log_path": "  /tmp/kdc.log  ",
		"format":   "  MIT-KDC  ",
		"follow":   "false",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.logPath != "/tmp/kdc.log" || s.format != formatMITKDC || s.follow {
		t.Fatalf("unexpected open state: path=%q format=%q follow=%v", s.logPath, s.format, s.follow)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestWinEventParserEdgeCasesP57(t *testing.T) {
	fixed := time.Date(2026, 7, 1, 8, 30, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }

	// Non-Kerberos event ID is ignored.
	f, err := s.parseWinEventLine([]byte(`{"EventID":4624,"ServiceName":"svc_ai","TicketEncryptionType":"0x17"}`))
	if err != nil || len(f) != 0 {
		t.Fatalf("event 4624 = (%+v, %v), want empty nil", f, err)
	}

	// Flat snake_case JSON with SPN containing host + realm and explicit timestamp.
	line := `{"event_id":"4769","service_name":"MSSQLSvc/db01.corp:1433@CORP.LOCAL","account_name":"bob","ticket_encryption_type":"23","failure_code":"0x00000000","ip_address":"192.0.2.10","timestamp":"2026-07-02 09:15:00"}`
	f, err = s.parseWinEventLine([]byte(line))
	if err != nil || len(f) != 1 {
		t.Fatalf("flat event = (%+v, %v), want 1 finding", f, err)
	}
	if f[0].Kind != "kerberoasting" || f[0].SubjectRef != "MSSQLSvc" {
		t.Fatalf("finding = (%q, %q), want (kerberoasting, MSSQLSvc)", f[0].Kind, f[0].SubjectRef)
	}
	wantTime := time.Date(2026, 7, 2, 9, 15, 0, 0, time.UTC)
	if !f[0].OccurredAt.Equal(wantTime) {
		t.Fatalf("OccurredAt = %v, want %v", f[0].OccurredAt, wantTime)
	}

	// "data" nested wrapper with unparseable timestamp falls back to clock.
	lineData := `{"id":4769,"data":{"service":"svc_ml","user":"carol","etype":"0x18","status":"0","time":"not-a-time"}}`
	f, err = s.parseWinEventLine([]byte(lineData))
	if err != nil || len(f) != 1 {
		t.Fatalf("data-wrapped event = (%+v, %v), want 1 finding", f, err)
	}
	if !f[0].OccurredAt.Equal(fixed) {
		t.Fatalf("fallback OccurredAt = %v, want %v", f[0].OccurredAt, fixed)
	}

	// Malformed JSON line returns error (which Gather skips).
	if _, err := s.parseWinEventLine([]byte(`{not-json`)); err == nil {
		t.Fatal("expected JSON parse error")
	}

	if !isMachinePrincipal("HOST01$@CORP.LOCAL") || isMachinePrincipal("svc_app@CORP.LOCAL") {
		t.Fatal("unexpected isMachinePrincipal classification")
	}
	if got := serviceAccount("HTTP/web.corp@CORP"); got != "HTTP" {
		t.Fatalf("serviceAccount = %q, want HTTP", got)
	}
}

func TestMITLineFallbackAndASReqP57(t *testing.T) {
	s := New()
	s.now = func() time.Time { return time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC) }

	// Unrelated KDC log line is ignored.
	if f, err := s.parseMITLine([]byte("Jun 06 12:00:00 kdc krb5kdc[1](info): commencing operation")); err != nil || len(f) != 0 {
		t.Fatalf("unrelated line = (%+v, %v)", f, err)
	}

	// Older TGS_REQ without tkt= falls back to weakest requested etype (23 over 1).
	fallbackLine := `Jun 06 12:00:00 kdc krb5kdc[42](info): TGS_REQ (3 etypes {18 1 23}) 10.0.0.5: ISSUE: authtime 1780000000, alice@CORP for svc_gpu@CORP,`
	f, err := s.parseMITLine([]byte(fallbackLine))
	if err != nil || len(f) != 1 || f[0].Kind != "kerberoasting" || f[0].SubjectRef != "svc_gpu" {
		t.Fatalf("fallback TGS_REQ = (%+v, %v)", f, err)
	}

	// AS_REQ with RC4 ticket yields weak_kerberos_cipher (Medium) with TGT label.
	asLine := `Jun 06 12:00:00 kdc krb5kdc[42](info): AS_REQ (2 etypes {23 18}) 2001:db8::5: ISSUE: authtime 1780000000, etypes {rep=18 tkt=23 ses=18}, legacy_user@CORP for krbtgt/CORP@CORP`
	f, err = s.parseMITLine([]byte(asLine))
	if err != nil || len(f) != 1 || f[0].Kind != "weak_kerberos_cipher" || !strings.Contains(f[0].Title, "TGT (AS-REQ)") {
		t.Fatalf("AS_REQ RC4 = (%+v, %v)", f, err)
	}

	// Machine principal with legacy DES-CRC (1) is excluded from kerberoasting but still emits weak_kerberos_cipher.
	desMachine := `Jun 06 12:00:00 kdc krb5kdc[42](info): TGS_REQ (1 etypes {1}) 10.0.0.8: ISSUE: authtime 1780000000, etypes {rep=1 tkt=1 ses=1}, host@CORP for WIN-NODE$@CORP`
	f, err = s.parseMITLine([]byte(desMachine))
	if err != nil || len(f) != 1 || f[0].Kind != "weak_kerberos_cipher" || !strings.Contains(f[0].Title, "legacy DES") {
		t.Fatalf("DES machine = (%+v, %v)", f, err)
	}

	// Helper edge cases for mitClient / mitEtypes / mitFieldBefore / mitFieldAfter / mitTicketEtype.
	if got := mitClient("no-paren-here"); got != "" {
		t.Fatalf("mitClient(no paren) = %q", got)
	}
	if got := mitClient("(info) notanip ISSUE"); got != "" {
		t.Fatalf("mitClient(non-ip) = %q", got)
	}
	if got := mitClient("(info) 2001:db8::1: ISSUE"); got != "2001:db8::1" {
		t.Fatalf("mitClient(ipv6) = %q", got)
	}
	if got := mitEtypes("etypes {18 17"); got != nil {
		t.Fatalf("unclosed mitEtypes = %v", got)
	}
	if got := mitFieldBefore(" for svc", " for "); got != "" {
		t.Fatalf("mitFieldBefore empty = %q", got)
	}
	if got := mitFieldAfter("no marker", " for "); got != "" {
		t.Fatalf("mitFieldAfter missing = %q", got)
	}
	if num, nm := mitTicketEtype("tkt=abc"); num != 0 || nm != "" {
		t.Fatalf("mitTicketEtype non-numeric = (%d, %q)", num, nm)
	}
}

func TestEtypeAndStatusHelpersP57(t *testing.T) {
	if e := parseEtype("0x11"); e.num != etypeAES128 || e.weak || !e.known {
		t.Fatalf("AES128 etype = %+v", e)
	}
	if e := parseEtype("1"); e.num != etypeDESCRC || !e.weak || e.label() != "des-cbc-crc" {
		t.Fatalf("DES-CRC etype = %+v", e)
	}
	if e := parseEtype("24"); e.num != etypeRC4Exp || !e.weak || e.label() != "rc4-hmac-exp" {
		t.Fatalf("RC4-exp etype = %+v", e)
	}
	if e := parseEtype("99"); e.num != 99 || e.weak || e.known || e.label() != "etype-99" {
		t.Fatalf("unknown etype = %+v", e)
	}
	if e := parseEtype("not-a-num"); e.num != 0 || e.known {
		t.Fatalf("invalid etype = %+v", e)
	}

	if num, nm := weakestEtype([]int{etypeAES256, etypeDESCRC, etypeDESMD5}); num != etypeDESMD5 || nm != "des-cbc-md5" {
		t.Fatalf("weakestEtype(DES) = (%d, %q)", num, nm)
	}
	if num, nm := weakestEtype([]int{etypeAES128, etypeAES256}); num != 0 || nm != "" {
		t.Fatalf("weakestEtype(strong) = (%d, %q)", num, nm)
	}

	for _, okStatus := range []string{"", "0", "0x0", " 0X00000000 "} {
		if !succeeded(okStatus) {
			t.Fatalf("succeeded(%q) = false, want true", okStatus)
		}
	}
	if succeeded("0x18") {
		t.Fatal("succeeded(0x18) = true, want false")
	}

	if eventName(eventTGT) != "TGT (AS-REQ)" || eventName(eventTGS) != "TGS-REQ" || eventName(9999) != "kerberos" {
		t.Fatal("unexpected eventName output")
	}
}

func TestGatherSkipsMalformedAndPropagatesSinkErrorP57(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kdc.log")
	content := "{bad-json\n" +
		`{"EventID":4769,"EventData":{"ServiceName":"svc_ai","TicketEncryptionType":"0x17","Status":"0x0"}}` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"log_path": path,
		"format":   formatWinEventJSON,
		"follow":   "false",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	wantErr := errors.New("sink-boom")
	err := s.Gather(context.Background(), errSinkP57{err: wantErr})
	if !errors.Is(err, wantErr) {
		t.Fatalf("Gather error = %v, want %v", err, wantErr)
	}
}
