// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package email

import (
	"bytes"
	"mime"
	"net/mail"
	"testing"

	"github.com/olivaresai/olivares/sdk"
)

// A title is text from outside: whatever it holds stays inside the Subject, and a name
// or title outside ASCII is encoded as RFC 2047 asks.
func TestHeadersHoldOnlyTheirOwnText(t *testing.T) {
	o := New()
	o.fromAddr, o.fromName = "alerts@example.test", "Zoë at Example"
	raw, err := o.buildMessage(sdk.Notification{Title: "Naïve limit reached\r\nBcc: someone@example.test\r\n\r\nnew body"}, []string{"ops@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got := msg.Header.Get("Bcc"); got != "" {
		t.Fatalf("the title added a header: Bcc: %s", got)
	}
	got, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || got != "Naïve limit reached\r\nBcc: someone@example.test\r\n\r\nnew body" {
		t.Fatalf("subject = %q, %v", got, err)
	}
	from, err := msg.Header.AddressList("From")
	if err != nil || len(from) != 1 || from[0].Name != "Zoë at Example" {
		t.Fatalf("from = %v, %v", from, err)
	}
	for _, line := range bytes.Split(raw[:bytes.Index(raw, []byte("\r\n\r\n"))], []byte("\r\n")) {
		for _, b := range line {
			if b > 126 {
				t.Fatalf("a header holds bytes outside ASCII: %q", line)
			}
		}
	}
}
