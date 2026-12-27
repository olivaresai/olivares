// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package email

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

// A server that offers no TLS never gets the password, not even one that insecure_no_tls
// allows, and the error says TLS is what is missing, whether or not the server offers to
// take a password in clear.
func TestAPasswordIsNotSentWithoutTLSAndTheReasonIsNamed(t *testing.T) {
	for name, tc := range map[string]struct{ greeting, allowed string }{
		"the server takes a password in clear": {"250-relay.test\r\n250 AUTH PLAIN\r\n", "false"},
		"the server takes no password":         {"250 relay.test\r\n", "false"},
		"allowed, and it takes a password":     {"250-relay.test\r\n250 AUTH PLAIN\r\n", "true"},
		"allowed, and it takes no password":    {"250 relay.test\r\n", "true"},
	} {
		t.Run(name, func(t *testing.T) {
			sent := make(chan string, 1)
			o := New().WithDialer(func(context.Context, string, string) (net.Conn, error) {
				client, server := net.Pipe()
				go func() {
					var got strings.Builder
					defer func() { _ = server.Close(); sent <- got.String() }()
					r := bufio.NewReader(server)
					_, _ = fmt.Fprint(server, "220 relay.test ESMTP\r\n")
					for {
						line, err := r.ReadString('\n')
						if err != nil {
							return
						}
						got.WriteString(line)
						_, _ = fmt.Fprint(server, tc.greeting)
					}
				}()
				return client, nil
			})
			if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
				cfgSMTPHost:      "relay.test",
				cfgSMTPUsername:  "user",
				cfgSMTPPassword:  "a-password",
				cfgFrom:          "alerts@example.test",
				cfgTo:            "ops@example.test",
				cfgInsecureNoTLS: tc.allowed,
			}}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err := o.Notify(ctx, sdk.Notification{Title: "Limit reached"})
			if !errors.Is(err, sdk.ErrTLSRequired) {
				t.Fatalf("error = %v, want one that says TLS is required", err)
			}
			if got := <-sent; strings.Contains(got, "AUTH") || strings.Contains(got, "MAIL") {
				t.Fatalf("the server was sent %q", got)
			}
		})
	}
}
