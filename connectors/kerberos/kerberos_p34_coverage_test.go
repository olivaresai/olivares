// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kerberos

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p34Sink struct {
	obs []model.Observation
}

func (s *p34Sink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func p34FixedTime() time.Time {
	return time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC)
}

func TestSourceDescriptorAndOpenP34(t *testing.T) {
	t.Parallel()

	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 3 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"format": "  MIT-KDC  ", "follow": "false"}}); err != nil {
		t.Fatalf("Open(mit-kdc) error: %v", err)
	}
	if src.format != formatMITKDC || src.follow {
		t.Errorf("Open state = (format=%q, follow=%v), want (mit-kdc, false)", src.format, src.follow)
	}

	if err := src.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatalf("Open(default) error: %v", err)
	}
	if src.format != formatWinEventJSON || !src.follow {
		t.Errorf("default Open state = (format=%q, follow=%v)", src.format, src.follow)
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"format": "unsupported"}}); err == nil {
		t.Errorf("expected error for unknown format")
	}

	// Empty log_path makes Gather a no-op.
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"format": formatWinEventJSON}}); err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	if err := src.Gather(context.Background(), &p34Sink{}); err != nil {
		t.Errorf("Gather(empty log_path) error: %v", err)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Errorf("Close() error: %v", err)
	}
}

func TestParseWinEventLineP34(t *testing.T) {
	t.Parallel()

	src := New()
	src.now = p34FixedTime

	cases := []struct {
		name      string
		line      string
		wantErr   bool
		wantCount int
		wantKind  string
		wantSev   model.Severity
		wantRef   string
	}{
		{
			name:      "4769 rc4 user spn kerberoasting",
			line:      `{"EventID":4769,"EventData":{"ServiceName":"MSSQLSvc/db01:1433@CORP","TargetUserName":"alice","TicketEncryptionType":"0x17","Status":"0x0","IpAddress":"10.0.0.5"},"TimeCreated":"2026-07-02T09:00:00Z"}`,
			wantCount: 1,
			wantKind:  "kerberoasting",
			wantSev:   model.SeverityHigh,
			wantRef:   "MSSQLSvc",
		},
		{
			name:      "4769 machine account excluded",
			line:      `{"event_id":4769,"service_name":"WIN-SQL$@CORP","target_user_name":"alice","ticket_encryption_type":"0x17","status":"0"}`,
			wantCount: 0,
		},
		{
			name:      "4769 krbtgt excluded",
			line:      `{"event_id":4769,"service_name":"krbtgt/CORP@CORP","target_user_name":"alice","ticket_encryption_type":"23","status":""}`,
			wantCount: 0,
		},
		{
			name:      "4769 strong aes256 ignored",
			line:      `{"event_id":4769,"service_name":"svc_app","ticket_encryption_type":"0x12","status":"0x00000000"}`,
			wantCount: 0,
		},
		{
			name:      "4769 denied status ignored",
			line:      `{"event_id":4769,"service_name":"svc_app","ticket_encryption_type":"0x17","status":"0x18"}`,
			wantCount: 0,
		},
		{
			name:      "4768 rc4 tgt weak cipher",
			line:      `{"EventID":4768,"event_data":{"TargetUserName":"svc_batch","TicketEncryptionType":"0x17","Status":"0x0"}}`,
			wantCount: 1,
			wantKind:  "weak_kerberos_cipher",
			wantSev:   model.SeverityMedium,
			wantRef:   "svc_batch",
		},
		{
			name:      "4769 legacy des on machine account still weak cipher",
			line:      `{"id":4769,"service":"HOST$@CORP","account":"bob","etype":"1","status":"0"}`,
			wantCount: 1,
			wantKind:  "weak_kerberos_cipher",
			wantSev:   model.SeverityMedium,
			wantRef:   "HOST$",
		},
		{
			name:      "non-kerberos event ignored",
			line:      `{"EventID":4624,"ServiceName":"svc_app","TicketEncryptionType":"0x17"}`,
			wantCount: 0,
		},
		{
			name:    "invalid json",
			line:    `{not-json`,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings, err := src.parseWinEventLine([]byte(tc.line))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(findings) != tc.wantCount {
				t.Fatalf("len(findings) = %d, want %d (%+v)", len(findings), tc.wantCount, findings)
			}
			if tc.wantCount == 1 {
				f := findings[0]
				if f.Kind != tc.wantKind || f.Severity != tc.wantSev || f.SubjectRef != tc.wantRef {
					t.Errorf("finding = %+v, want kind=%s sev=%s ref=%s", f, tc.wantKind, tc.wantSev, tc.wantRef)
				}
				if f.DetailHash == "" {
					t.Errorf("expected non-empty DetailHash")
				}
			}
		})
	}
}

func TestParseMITLineP34(t *testing.T) {
	t.Parallel()

	src := New()
	src.now = p34FixedTime

	cases := []struct {
		name      string
		line      string
		wantCount int
		wantKind  string
	}{
		{
			name:      "tgs issued rc4",
			line:      "Jul 02 10:00:00 kdc krb5kdc[123](info): TGS_REQ (3 etypes {23 18 17}) 10.0.1.9: ISSUE: authtime 1700000, etypes {rep=18 tkt=23 ses=18}, alice@CORP for HTTP/app.corp@CORP",
			wantCount: 1,
			wantKind:  "kerberoasting",
		},
		{
			name:      "tgs fallback to weakest requested",
			line:      "Jul 02 10:00:00 kdc krb5kdc[123](info): TGS_REQ (2 etypes {18 3}) 10.0.1.9: ISSUE: alice@CORP for svc_etl/host@CORP,",
			wantCount: 1,
			wantKind:  "kerberoasting",
		},
		{
			name:      "tgs strong ticket cipher only",
			line:      "Jul 02 10:00:00 kdc krb5kdc[123](info): TGS_REQ (2 etypes {18 17}) 10.0.1.9: ISSUE: etypes {rep=18 tkt=18 ses=18}, alice@CORP for HTTP/app.corp@CORP",
			wantCount: 0,
		},
		{
			name:      "as_req rc4 tgt",
			line:      "Jul 02 10:00:00 kdc krb5kdc[123](info): AS_REQ (2 etypes {23 18}) 10.0.1.9: ISSUE: etypes {rep=23 tkt=23 ses=23}, bob@CORP for krbtgt/CORP@CORP",
			wantCount: 1,
			wantKind:  "weak_kerberos_cipher",
		},
		{
			name:      "unrelated log line",
			line:      "Jul 02 10:00:00 kdc krb5kdc[123](info): commencing operation",
			wantCount: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings, err := src.parseMITLine([]byte(tc.line))
			if err != nil {
				t.Fatalf("parseMITLine() error: %v", err)
			}
			if len(findings) != tc.wantCount {
				t.Fatalf("len(findings) = %d, want %d", len(findings), tc.wantCount)
			}
			if tc.wantCount == 1 && findings[0].Kind != tc.wantKind {
				t.Errorf("kind = %q, want %q", findings[0].Kind, tc.wantKind)
			}
		})
	}
}

func TestKerberosHelpersAndBatchGatherP34(t *testing.T) {
	t.Parallel()

	// etype helpers
	if got := (etypeInfo{num: 99}).label(); got != "etype-99" {
		t.Errorf("unknown etype label = %q, want etype-99", got)
	}
	if got := parseEtype("bad"); got.known || got.weak {
		t.Errorf("parseEtype(bad) = %+v", got)
	}
	if num, nm := weakestEtype([]int{etypeAES128, etypeDESCRC, etypeRC4}); num != etypeRC4 || nm != "rc4-hmac" {
		t.Errorf("weakestEtype = (%d, %q), want (23, rc4-hmac)", num, nm)
	}
	if num, nm := weakestEtype([]int{etypeAES128, etypeAES256}); num != 0 || nm != "" {
		t.Errorf("weakestEtype(strong) = (%d, %q), want (0, '')", num, nm)
	}

	// small helpers
	if !isMachinePrincipal("DC01$@CORP") || isMachinePrincipal("svc_app@CORP") {
		t.Errorf("isMachinePrincipal mismatch")
	}
	if got := serviceAccount("MSSQLSvc/db:1433@CORP"); got != "MSSQLSvc" {
		t.Errorf("serviceAccount = %q, want MSSQLSvc", got)
	}
	if got := serviceAccount("svc_bare"); got != "svc_bare" {
		t.Errorf("serviceAccount(bare) = %q, want svc_bare", got)
	}
	if eventName(eventTGT) != "TGT (AS-REQ)" || eventName(eventTGS) != "TGS-REQ" || eventName(999) != "kerberos" {
		t.Errorf("eventName mismatch")
	}
	if got := mitClient("no parens here"); got != "" {
		t.Errorf("mitClient(no parens) = %q", got)
	}
	if got := mitClient("krb5kdc(info): notanip ISSUE"); got != "" {
		t.Errorf("mitClient(non-ip) = %q", got)
	}
	if got := mitFieldBefore(" for svc", " for "); got != "" {
		t.Errorf("mitFieldBefore(empty) = %q", got)
	}
	if got := mitFieldAfter("no marker", " for "); got != "" {
		t.Errorf("mitFieldAfter(missing) = %q", got)
	}

	// Batch Gather on a temporary log file (skips malformed lines, emits valid findings).
	dir := t.TempDir()
	logFile := filepath.Join(dir, "kdc.jsonl")
	content := strings.Join([]string{
		"not-json-line",
		`{"EventID":4769,"ServiceName":"svc_ai","TargetUserName":"eve","TicketEncryptionType":"0x17","Status":"0x0"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(logFile, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp log: %v", err)
	}

	src := New()
	src.now = p34FixedTime
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"log_path": logFile,
		"format":   formatWinEventJSON,
		"follow":   "false",
	}}); err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	sink := &p34Sink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather() error: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("emitted %d observations, want 1", len(sink.obs))
	}
}
