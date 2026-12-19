// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package twilio

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/olivaresai/olivares/sdk"
)

func TestDescriptorAndClose(t *testing.T) {
	o := New()
	desc := o.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeOutput || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor metadata: %+v", desc)
	}
	if len(desc.ConfigFields) != 7 {
		t.Fatalf("len(ConfigFields) = %d, want 7", len(desc.ConfigFields))
	}
	if err := o.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestOpenValidationAndNormalization(t *testing.T) {
	// Missing account_sid.
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgAuthToken: testToken,
		cfgFrom:      "+15017122661",
	}}); err == nil {
		t.Fatal("expected error for missing account_sid")
	}

	// Trailing slash stripped from api_base and custom max_attempts applied.
	o := New()
	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgAccountSID: " " + testSID + " ",
		cfgAuthToken:  testToken,
		cfgFrom:       " +15017122661 ",
		cfgAPIBase:    "https://api.twilio.test///",
		cfgMaxAtt:     "2",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if o.accountSID != testSID || o.from != "+15017122661" || o.apiBase != "https://api.twilio.test" || o.maxAtt != 2 {
		t.Fatalf("unexpected normalized config: sid=%q from=%q base=%q maxAtt=%d", o.accountSID, o.from, o.apiBase, o.maxAtt)
	}
}

func TestNotifyErrorAndRecipientOverridePaths(t *testing.T) {
	t.Run("notify_before_open", func(t *testing.T) {
		err := New().Notify(context.Background(), sdk.Notification{Title: "hello"})
		if err == nil || !strings.Contains(err.Error(), "before Open") {
			t.Fatalf("err = %v, want before Open error", err)
		}
	})

	t.Run("notify_without_recipient", func(t *testing.T) {
		doer := &captureDoer{responses: []stubResp{{status: 201, body: `{}`}}}
		o := openTwilio(t, doer, map[string]string{cfgTo: ""})
		err := o.Notify(context.Background(), sdk.Notification{Title: "alert"})
		if err == nil || !strings.Contains(err.Error(), "no recipient") {
			t.Fatalf("err = %v, want no recipient error", err)
		}
		if doer.calls != 0 {
			t.Fatalf("expected zero HTTP calls, got %d", doer.calls)
		}
	})

	t.Run("fields_to_overrides_default_recipient", func(t *testing.T) {
		doer := &captureDoer{responses: []stubResp{{status: 201, body: `{}`}}}
		o := openTwilio(t, doer, nil)
		err := o.Notify(context.Background(), sdk.Notification{
			Title:  "SEV1",
			Fields: map[string]string{fieldTo: " +15550001111 "},
		})
		if err != nil {
			t.Fatalf("Notify: %v", err)
		}
		form, err := url.ParseQuery(string(doer.reqs[0].body))
		if err != nil {
			t.Fatalf("ParseQuery: %v", err)
		}
		if got := form.Get("To"); got != "+15550001111" {
			t.Fatalf("To = %q, want +15550001111", got)
		}
	})
}

func TestMessageTextTable(t *testing.T) {
	longASCII := strings.Repeat("a", maxBodyLen+25)
	longUTF8 := strings.Repeat("\u00e9", maxBodyLen+10)

	cases := []struct {
		name      string
		n         sdk.Notification
		want      string
		wantRunes int
	}{
		{"empty_placeholder", sdk.Notification{}, "olivares notification", 0},
		{"title_only", sdk.Notification{Title: "Incident"}, "Incident", 0},
		{"body_only", sdk.Notification{Body: "Details"}, "Details", 0},
		{"title_and_body", sdk.Notification{Title: "SEV1", Body: "DB down"}, "SEV1\nDB down", 0},
		{"ascii_truncated", sdk.Notification{Body: longASCII}, strings.Repeat("a", maxBodyLen), maxBodyLen},
		{"utf8_truncated_by_rune", sdk.Notification{Body: longUTF8}, strings.Repeat("\u00e9", maxBodyLen), maxBodyLen},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := messageText(tc.n)
			if got != tc.want {
				t.Fatalf("messageText len=%d, want len=%d", len(got), len(tc.want))
			}
			if tc.wantRunes > 0 && utf8.RuneCountInString(got) != tc.wantRunes {
				t.Fatalf("rune count = %d, want %d", utf8.RuneCountInString(got), tc.wantRunes)
			}
		})
	}
}
