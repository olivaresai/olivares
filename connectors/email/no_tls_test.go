// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package email

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

// plainRelay is an SMTP server that offers no STARTTLS. It returns every line it was sent.
func plainRelay(t *testing.T) (dial func(context.Context, string, string) (net.Conn, error), sent func() string) {
	t.Helper()
	client, server := net.Pipe()
	done := make(chan string, 1)
	go func() {
		var got strings.Builder
		defer func() { _ = server.Close(); done <- got.String() }()
		r := bufio.NewReader(server)
		say := func(s string) { _, _ = fmt.Fprint(server, s+"\r\n") }
		say("220 relay.test ESMTP")
		inData := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			got.WriteString(line)
			switch {
			case inData:
				if line == ".\r\n" {
					inData = false
					say("250 queued")
				}
			case strings.HasPrefix(line, "DATA"):
				inData = true
				say("354 go on")
			case strings.HasPrefix(line, "QUIT"):
				say("221 bye")
				return
			default:
				say("250 relay.test")
			}
		}
	}()
	return func(context.Context, string, string) (net.Conn, error) { return client, nil },
		func() string { _ = client.Close(); return <-done }
}

// Without TLS a message is sent only when the operator allowed it: otherwise nothing of
// it leaves, neither its addresses nor its text, and the error names the setting.
func TestAServerWithoutTLSIsRefusedUnlessAllowed(t *testing.T) {
	for _, tc := range []struct {
		name, setting string
		allowed       bool
	}{
		{"by default", "", false},
		{"insecure_no_tls=false", "false", false},
		{"insecure_no_tls=true", "true", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dial, sent := plainRelay(t)
			o := New().WithDialer(dial)
			settings := map[string]string{
				cfgSMTPHost: "relay.test", cfgFrom: "alerts@example.test", cfgTo: "ops@example.test",
			}
			if tc.setting != "" {
				settings[cfgInsecureNoTLS] = tc.setting
			}
			if err := o.Open(context.Background(), sdk.Config{Settings: settings}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err := o.Notify(ctx, sdk.Notification{Title: "Limit reached", Body: "the private text"})
			got := sent()
			if tc.allowed {
				if err != nil || !strings.Contains(got, "the private text") {
					t.Fatalf("an allowed relay got %q, %v", got, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), `"insecure_no_tls": "true"`) {
				t.Fatalf("error = %v, want one that shows the setting as the file takes it", err)
			}
			for _, private := range []string{"the private text", "Limit reached", "alerts@example.test", "ops@example.test"} {
				if strings.Contains(got, private) {
					t.Fatalf("%q was sent in clear: %q", private, got)
				}
			}
		})
	}
}
