// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package email

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func p30GenerateRSAKeyPEM(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	block := &pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}
	return string(pem.EncodeToMemory(block))
}

func TestOutputDescriptorOpenCloseP30(t *testing.T) {
	o := New()
	desc := o.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeOutput || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	secrets := map[string]bool{}
	for _, f := range desc.ConfigFields {
		if f.Secret {
			secrets[f.Key] = true
		}
	}
	for _, key := range []string{cfgSMTPUsername, cfgSMTPPassword, cfgDKIMKey} {
		if !secrets[key] {
			t.Errorf("expected config field %q to be marked Secret", key)
		}
	}

	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err == nil {
		t.Error("Open without smtp_host succeeded, want error")
	}
	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{cfgSMTPHost: "smtp.example.com"}}); err == nil {
		t.Error("Open without from succeeded, want error")
	}
	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgSMTPHost:     "smtp.example.com",
		cfgFrom:         "alerts@example.com",
		cfgDKIMDomain:   "example.com",
		cfgDKIMSelector: "sel1",
		cfgDKIMKey:      "not-a-valid-pem",
	}}); err == nil {
		t.Error("Open with invalid DKIM key succeeded, want error")
	}

	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgSMTPHost:     "smtp.example.com",
		cfgSMTPPort:     "2525",
		cfgFrom:         "alerts@example.com",
		cfgFromName:     "Olivares Alerts",
		cfgTo:           "a@example.com, b@example.com",
		cfgUnsubURL:     "https://example.com/unsub",
		cfgUnsubMailto:  "unsub@example.com",
		cfgDKIMDomain:   "example.com",
		cfgDKIMSelector: "s1",
		cfgDKIMKey:      p30GenerateRSAKeyPEM(t),
	}}); err != nil {
		t.Fatalf("Open valid config failed: %v", err)
	}
	if o.port != 2525 || len(o.defaultTo) != 2 || o.dkim == nil {
		t.Fatalf("unexpected Output state after Open: port=%d to=%v dkim=%v", o.port, o.defaultTo, o.dkim != nil)
	}
	if err := o.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestOutputNotifyAndBuildMessageP30(t *testing.T) {
	o := New()
	if err := o.Notify(context.Background(), sdk.Notification{Title: "early"}); err == nil {
		t.Fatal("Notify before Open succeeded, want error")
	}

	fixed := time.Date(2026, 6, 15, 11, 22, 33, 0, time.UTC)
	pemKey := p30GenerateRSAKeyPEM(t)
	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgSMTPHost:     "smtp.example.com",
		cfgFrom:         "alerts@example.com",
		cfgFromName:     "Olivares",
		cfgDKIMDomain:   "example.com",
		cfgDKIMSelector: "sel",
		cfgDKIMKey:      pemKey,
		cfgUnsubURL:     "https://example.com/unsub",
		cfgUnsubMailto:  "unsub@example.com",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	o.now = func() time.Time { return fixed }
	o.rid = func() (string, error) { return "0123456789abcdef", nil }

	// No defaultTo and no Fields["to"] -> error.
	if err := o.Notify(context.Background(), sdk.Notification{Title: "no rcpt"}); err == nil {
		t.Fatal("Notify with no recipients succeeded, want error")
	}

	var capturedMsg []byte
	var capturedFrom string
	var capturedTo []string
	o.send = func(_ context.Context, msg []byte, from string, to []string) error {
		capturedMsg = msg
		capturedFrom = from
		capturedTo = to
		return nil
	}

	err := o.Notify(context.Background(), sdk.Notification{
		Title:    "Policy Alert",
		Body:     "Drift detected",
		Severity: model.SeverityHigh,
		Tenant:   "acme",
		Fields: map[string]string{
			fieldTo: "ops@example.com, sec@example.com",
			"rule":  "R-42",
			"agent": "claude-code",
		},
	})
	if err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if capturedFrom != "alerts@example.com" || len(capturedTo) != 2 {
		t.Fatalf("unexpected envelope: from=%q to=%v", capturedFrom, capturedTo)
	}
	raw := string(capturedMsg)
	for _, want := range []string{
		"DKIM-Signature: ",
		"From: Olivares <alerts@example.com>\r\n",
		"To: ops@example.com, sec@example.com\r\n",
		"Subject: Policy Alert\r\n",
		"Message-ID: <0123456789abcdef@example.com>\r\n",
		"List-Unsubscribe: <https://example.com/unsub>, <mailto:unsub@example.com>\r\n",
		"List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n",
		"agent: claude-code\r\n",
		"rule: R-42\r\n",
		"severity: high\r\n",
		"tenant: acme\r\n",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("message missing %q:\n%s", want, raw)
		}
	}
	if strings.Contains(raw, "to: ops@example.com") {
		t.Errorf("recipient field should not be rendered in body:\n%s", raw)
	}

	// rid error falls back to zero message id.
	o.rid = func() (string, error) { return "", errors.New("rng down") }
	if got := o.messageID(); got != "<0000000000000000@example.com>" {
		t.Errorf("messageID fallback = %q", got)
	}

	// Mailto-only unsubscribe omits List-Unsubscribe-Post.
	o.unsubURL = ""
	o.unsubMailto = "mailto:already@example.com"
	o.dkim = nil
	msg, err := o.buildMessage(sdk.Notification{Body: "only body"}, []string{"u@example.com"})
	if err != nil {
		t.Fatalf("buildMessage: %v", err)
	}
	if !strings.Contains(string(msg), "List-Unsubscribe: <mailto:already@example.com>\r\n") {
		t.Errorf("missing mailto List-Unsubscribe:\n%s", string(msg))
	}
	if strings.Contains(string(msg), "List-Unsubscribe-Post") {
		t.Errorf("unexpected List-Unsubscribe-Post without HTTPS unsub URL:\n%s", string(msg))
	}

	// Send error wrapped.
	sendErr := errors.New("550 rejected")
	o.send = func(context.Context, []byte, string, []string) error { return sendErr }
	if err := o.Notify(context.Background(), sdk.Notification{Fields: map[string]string{fieldTo: "u@example.com"}}); !errors.Is(err, sendErr) {
		t.Fatalf("Notify error = %v, want wrap of %v", err, sendErr)
	}
}

func TestOutputDeliverWithInMemorySMTPP30(t *testing.T) {
	t.Run("plain delivery via net.Pipe", func(t *testing.T) {
		dataCh := make(chan string, 1)
		o := New().WithDialer(func(_ context.Context, _, _ string) (net.Conn, error) {
			clientConn, serverConn := net.Pipe()
			go func() {
				var gotData strings.Builder
				defer func() {
					dataCh <- gotData.String()
					_ = serverConn.Close()
				}()
				r := bufio.NewReader(serverConn)
				write := func(s string) { _, _ = fmt.Fprint(serverConn, s) }
				write("220 mock.smtp ESMTP ready\r\n")
				inData := false
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if inData {
						if line == ".\r\n" {
							inData = false
							write("250 OK queued\r\n")
							continue
						}
						gotData.WriteString(line)
						continue
					}
					upper := strings.ToUpper(strings.TrimSpace(line))
					switch {
					case strings.HasPrefix(upper, "EHLO"):
						write("250-mock.smtp\r\n250 SIZE 10485760\r\n")
					case strings.HasPrefix(upper, "MAIL FROM:"), strings.HasPrefix(upper, "RCPT TO:"):
						write("250 OK\r\n")
					case upper == "DATA":
						inData = true
						write("354 End data with <CR><LF>.<CR><LF>\r\n")
					case upper == "QUIT":
						write("221 Bye\r\n")
						return
					default:
						write("250 OK\r\n")
					}
				}
			}()
			return clientConn, nil
		})
		if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
			cfgSMTPHost:      "localhost",
			cfgSMTPPort:      "25",
			cfgFrom:          "sender@example.com",
			cfgTo:            "rcpt@example.com",
			cfgInsecureNoTLS: "true",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := o.Notify(ctx, sdk.Notification{Title: "Pipe test", Body: "hello smtp"}); err != nil {
			t.Fatalf("Notify over net.Pipe: %v", err)
		}
		received := <-dataCh
		if !strings.Contains(received, "Subject: Pipe test") || !strings.Contains(received, "hello smtp") {
			t.Errorf("unexpected SMTP DATA received:\n%s", received)
		}
	})

	t.Run("AUTH fails when server does not advertise AUTH", func(t *testing.T) {
		o := New().WithDialer(func(_ context.Context, _, _ string) (net.Conn, error) {
			clientConn, serverConn := net.Pipe()
			go func() {
				defer func() { _ = serverConn.Close() }()
				r := bufio.NewReader(serverConn)
				_, _ = fmt.Fprint(serverConn, "220 mock.smtp ESMTP\r\n")
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					upper := strings.ToUpper(strings.TrimSpace(line))
					if strings.HasPrefix(upper, "EHLO") {
						_, _ = fmt.Fprint(serverConn, "250 mock.smtp\r\n")
					} else {
						_, _ = fmt.Fprint(serverConn, "221 Bye\r\n")
						return
					}
				}
			}()
			return clientConn, nil
		})
		if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
			cfgSMTPHost:      "localhost",
			cfgSMTPUsername:  "user",
			cfgSMTPPassword:  "pw",
			cfgFrom:          "sender@example.com",
			cfgTo:            "rcpt@example.com",
			cfgInsecureNoTLS: "true",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		err := o.Notify(context.Background(), sdk.Notification{Title: "auth test"})
		if err == nil || !strings.Contains(err.Error(), "AUTH") {
			t.Fatalf("expected AUTH error, got %v", err)
		}
	})

	t.Run("dial error propagates", func(t *testing.T) {
		dialErr := errors.New("egress blocked")
		o := New().WithDialer(func(context.Context, string, string) (net.Conn, error) {
			return nil, dialErr
		})
		if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
			cfgSMTPHost: "smtp.example.com",
			cfgFrom:     "sender@example.com",
			cfgTo:       "rcpt@example.com",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if err := o.Notify(context.Background(), sdk.Notification{Title: "blocked"}); !errors.Is(err, dialErr) {
			t.Fatalf("Notify error = %v, want %v", err, dialErr)
		}
	})
}

func TestEmailPureHelpersP30(t *testing.T) {
	if got := subject(sdk.Notification{Title: "  Title  ", Body: "body"}); got != "Title" {
		t.Errorf("subject(Title) = %q", got)
	}
	if got := subject(sdk.Notification{Body: "First line\r\nSecond line"}); got != "First line" {
		t.Errorf("subject(Body fallback) = %q", got)
	}
	if got := subject(sdk.Notification{}); got != defaultSubject {
		t.Errorf("subject(empty) = %q, want %q", got, defaultSubject)
	}

	if got := splitAddrs(" a@b.com , , c@d.com "); len(got) != 2 || got[0] != "a@b.com" || got[1] != "c@d.com" {
		t.Errorf("splitAddrs = %v", got)
	}
	if got := addrDomain("user@mail.example.com"); got != "mail.example.com" {
		t.Errorf("addrDomain = %q", got)
	}
	if got := addrDomain("no-domain@"); got != "localhost" {
		t.Errorf("addrDomain trailing @ = %q, want localhost", got)
	}
	if got := addrDomain("bare"); got != "localhost" {
		t.Errorf("addrDomain bare = %q, want localhost", got)
	}
	if got := firstLine("  hello \nworld"); got != "hello" {
		t.Errorf("firstLine = %q, want hello", got)
	}

	id, err := randomID()
	if err != nil || len(id) != 16 {
		t.Errorf("randomID() = (%q, %v), want 16-char hex", id, err)
	}
}
