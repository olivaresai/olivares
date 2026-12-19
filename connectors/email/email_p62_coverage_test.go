// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package email

import (
	"bufio"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func p62GenerateRSAKeys(t *testing.T) (*rsa.PrivateKey, string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	pkcs1 := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	der8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
	}
	pkcs8 := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der8})
	return key, string(pkcs1), string(pkcs8)
}

func TestDKIMSignerKeyFormatsAndValidationP62(t *testing.T) {
	// Empty key disables signing cleanly.
	signer, err := newDKIMSigner("", "", "   ")
	if err != nil || signer != nil {
		t.Fatalf("empty key = (%v, %v), want (nil, nil)", signer, err)
	}

	key, pkcs1PEM, pkcs8PEM := p62GenerateRSAKeys(t)

	// Missing domain or selector fails.
	if _, err := newDKIMSigner("", "sel", pkcs1PEM); err == nil {
		t.Error("expected error when domain is empty")
	}
	if _, err := newDKIMSigner("example.test", "", pkcs1PEM); err == nil {
		t.Error("expected error when selector is empty")
	}
	if _, err := newDKIMSigner("example.test", "sel", "not-pem"); err == nil {
		t.Error("expected error for invalid PEM")
	}

	// Non-RSA PKCS#8 key (ECDSA) is rejected.
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	ecDER, err := x509.MarshalPKCS8PrivateKey(ecKey)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey ec: %v", err)
	}
	ecPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecDER}))
	if _, err := newDKIMSigner("example.test", "sel", ecPEM); err == nil {
		t.Error("expected error for non-RSA PKCS#8 key")
	}

	// Both PKCS#1 and PKCS#8 succeed and produce verifiable RSA-SHA256 signatures.
	for name, pemStr := range map[string]string{"pkcs1": pkcs1PEM, "pkcs8": pkcs8PEM} {
		s, err := newDKIMSigner("example.test", "s1", pemStr)
		if err != nil || s == nil {
			t.Fatalf("%s newDKIMSigner: %v", name, err)
		}
		hs := []header{
			{"From", "alerts@example.test"},
			{"To", "ops@example.test"},
			{"Subject", "Alert"},
			{"X-Unsigned", "ignored"},
		}
		now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
		sigVal, err := s.sign(hs, []byte("hello world\r\n"), now)
		if err != nil {
			t.Fatalf("%s sign: %v", name, err)
		}
		if !strings.Contains(sigVal, "h=From:To:Subject;") || strings.Contains(sigVal, "X-Unsigned") {
			t.Errorf("%s unexpected h= tag in %q", name, sigVal)
		}
		idx := strings.Index(sigVal, "b=")
		if idx < 0 {
			t.Fatalf("%s missing b= tag", name)
		}
		rawSig, err := base64.StdEncoding.DecodeString(sigVal[idx+2:])
		if err != nil {
			t.Fatalf("%s decode b=: %v", name, err)
		}
		var sb strings.Builder
		for _, h := range presentSignedHeaders(hs) {
			sb.WriteString(canonicalizeHeaderRelaxed(h.name, h.value))
			sb.WriteString("\r\n")
		}
		sb.WriteString(canonicalizeHeaderRelaxed("DKIM-Signature", sigVal[:idx+2]))
		digest := sha256.Sum256([]byte(sb.String()))
		if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], rawSig); err != nil {
			t.Errorf("%s RSA signature verify failed: %v", name, err)
		}
	}
}

func TestDKIMRelaxedCanonicalizationP62(t *testing.T) {
	gotHdr := canonicalizeHeaderRelaxed("  Subject ", "  hello\r\n\t   world \t ")
	if gotHdr != "subject:hello world" {
		t.Errorf("canonicalizeHeaderRelaxed = %q, want %q", gotHdr, "subject:hello world")
	}

	if got := string(canonicalizeBodyRelaxed(nil)); got != "\r\n" {
		t.Errorf("empty body canon = %q, want CRLF", got)
	}
	body := []byte("line  \t one   \r\nline\t\ttwo\t\n\n\r\n")
	if got := string(canonicalizeBodyRelaxed(body)); got != "line one\r\nline two\r\n" {
		t.Errorf("canonicalizeBodyRelaxed = %q", got)
	}
	if got := collapseWSP("a \t  b\tc"); got != "a b c" {
		t.Errorf("collapseWSP = %q", got)
	}
}

func TestFormattingAndHelperEdgeCasesP62(t *testing.T) {
	o := New()
	o.fromAddr = "alerts@example.test"
	if o.fromHeader() != "alerts@example.test" {
		t.Errorf("fromHeader without name = %q", o.fromHeader())
	}
	o.fromName = "Alerts Bot"
	if o.fromHeader() != "Alerts Bot <alerts@example.test>" {
		t.Errorf("fromHeader with name = %q", o.fromHeader())
	}

	// listUnsubscribe combinations.
	if o.listUnsubscribe() != "" {
		t.Error("empty unsubscribe should return empty string")
	}
	o.unsubMailto = "unsub@example.test"
	if got := o.listUnsubscribe(); got != "<mailto:unsub@example.test>" {
		t.Errorf("mailto-only listUnsubscribe = %q", got)
	}
	o.unsubMailto = "mailto:already@example.test"
	o.unsubURL = "https://example.test/unsub"
	if got := o.listUnsubscribe(); got != "<https://example.test/unsub>, <mailto:already@example.test>" {
		t.Errorf("both listUnsubscribe = %q", got)
	}

	// messageID fallback when rid returns an error.
	o.rid = func() (string, error) { return "", errors.New("entropy error") }
	if got := o.messageID(); got != "<0000000000000000@example.test>" {
		t.Errorf("messageID fallback = %q", got)
	}

	// subject, firstLine, addrDomain, splitAddrs, renderBody.
	if subject(sdk.Notification{Body: "first line\nsecond"}) != "first line" {
		t.Error("subject should fall back to body first line")
	}
	if subject(sdk.Notification{}) != defaultSubject {
		t.Error("subject should fall back to defaultSubject")
	}
	if addrDomain("no-at-sign") != "localhost" || addrDomain("trailing@") != "localhost" || addrDomain("a@b.test") != "b.test" {
		t.Error("addrDomain returned unexpected result")
	}
	if got := splitAddrs(" a@x.test , , b@x.test "); len(got) != 2 || got[0] != "a@x.test" || got[1] != "b@x.test" {
		t.Errorf("splitAddrs = %v", got)
	}
	rendered := string(renderBody(sdk.Notification{
		Body:     "Alert text",
		Severity: model.SeverityHigh,
		Tenant:   "acme",
		Fields:   map[string]string{"to": "skip@x.test", "z": "last", "a": "first"},
	}))
	if strings.Contains(rendered, "skip@x.test") || !strings.Contains(rendered, "a: first\r\nz: last\r\nseverity: high\r\ntenant: acme\r\n") {
		t.Errorf("renderBody = %q", rendered)
	}
}

func TestNotifyValidationAndPipeDeliverP62(t *testing.T) {
	ctx := context.Background()
	o := New()
	if err := o.Notify(ctx, sdk.Notification{}); err == nil {
		t.Error("Notify before Open must fail")
	}
	if err := o.Open(ctx, sdk.Config{Settings: map[string]string{cfgFrom: "a@b.test"}}); err == nil {
		t.Error("Open without smtp_host must fail")
	}
	if err := o.Open(ctx, sdk.Config{Settings: map[string]string{cfgSMTPHost: "smtp.local"}}); err == nil {
		t.Error("Open without from must fail")
	}

	// Open without default recipient, then test missing recipient and Fields["to"] override.
	if err := o.Open(ctx, sdk.Config{Settings: map[string]string{
		cfgSMTPHost:      "smtp.local",
		cfgSMTPPort:      "25",
		cfgFrom:          "alerts@example.test",
		cfgInsecureNoTLS: "true",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := o.Notify(ctx, sdk.Notification{Title: "Hi"}); err == nil {
		t.Error("Notify without recipient must fail")
	}

	// Test deliver via WithDialer + in-memory net.Pipe mock SMTP server.
	var receivedData strings.Builder
	o.WithDialer(func(_ context.Context, _, _ string) (net.Conn, error) {
		cSide, sSide := net.Pipe()
		go func() {
			defer sSide.Close()
			r := bufio.NewReader(sSide)
			_, _ = sSide.Write([]byte("220 smtp.local ESMTP\r\n"))
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				upper := strings.ToUpper(strings.TrimSpace(line))
				switch {
				case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
					_, _ = sSide.Write([]byte("250 smtp.local\r\n"))
				case strings.HasPrefix(upper, "MAIL FROM:"):
					_, _ = sSide.Write([]byte("250 OK\r\n"))
				case strings.HasPrefix(upper, "RCPT TO:"):
					_, _ = sSide.Write([]byte("250 OK\r\n"))
				case upper == "DATA":
					_, _ = sSide.Write([]byte("354 End data with <CR><LF>.<CR><LF>\r\n"))
					for {
						dl, derr := r.ReadString('\n')
						if derr != nil || dl == ".\r\n" {
							break
						}
						receivedData.WriteString(dl)
					}
					_, _ = sSide.Write([]byte("250 Queued\r\n"))
				case upper == "QUIT":
					_, _ = sSide.Write([]byte("221 Bye\r\n"))
					return
				default:
					_, _ = sSide.Write([]byte("250 OK\r\n"))
				}
			}
		}()
		return cSide, nil
	})
	o.now = func() time.Time { return time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC) }
	o.rid = func() (string, error) { return "deadbeef01020304", nil }

	if err := o.Notify(ctx, sdk.Notification{
		Title:  "Pipe test",
		Body:   "delivered via pipe",
		Fields: map[string]string{fieldTo: "oncall@example.test"},
	}); err != nil {
		t.Fatalf("Notify over pipe: %v", err)
	}
	if !strings.Contains(receivedData.String(), "Subject: Pipe test") || !strings.Contains(receivedData.String(), "delivered via pipe") {
		t.Errorf("unexpected SMTP DATA payload: %q", receivedData.String())
	}
	if err := o.Close(ctx); err != nil {
		t.Errorf("Close: %v", err)
	}
}
