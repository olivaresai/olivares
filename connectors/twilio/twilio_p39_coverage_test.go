// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package twilio

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/olivaresai/olivares/sdk"
)

func TestDescriptorAndCloseP39(t *testing.T) {
	o := New()
	d := o.Descriptor()

	if d.Name != Name {
		t.Fatalf("Descriptor.Name = %q, want %q", d.Name, Name)
	}
	if d.Version != "0.1.0" || d.APIVersion != sdk.APIVersion || d.Type != sdk.TypeOutput {
		t.Fatalf("unexpected Descriptor header: %+v", d)
	}
	if d.Title == "" || d.Description == "" {
		t.Fatalf("Title/Description must be non-empty")
	}

	wantFields := map[string]struct {
		required bool
		secret   bool
		def      string
	}{
		cfgAccountSID: {required: true, secret: false, def: ""},
		cfgAuthToken:  {required: true, secret: true, def: ""},
		cfgFrom:       {required: false, secret: false, def: ""},
		cfgMsgService: {required: false, secret: false, def: ""},
		cfgTo:         {required: false, secret: false, def: ""},
		cfgAPIBase:    {required: false, secret: false, def: defaultAPIBase},
		cfgMaxAtt:     {required: false, secret: false, def: strconv.Itoa(defaultMaxAttempts)},
	}
	if len(d.ConfigFields) != len(wantFields) {
		t.Fatalf("len(ConfigFields) = %d, want %d", len(d.ConfigFields), len(wantFields))
	}
	for _, f := range d.ConfigFields {
		w, ok := wantFields[f.Key]
		if !ok {
			t.Errorf("unexpected ConfigField key %q", f.Key)
			continue
		}
		if f.Required != w.required || f.Secret != w.secret || f.Default != w.def {
			t.Errorf("ConfigField %q = %+v, want required=%v secret=%v default=%q", f.Key, f, w.required, w.secret, w.def)
		}
	}

	if err := o.Close(context.Background()); err != nil {
		t.Fatalf("Close() = %v, want nil", err)
	}
}

func TestOpenValidationAndNormalizationP39(t *testing.T) {
	cases := []struct {
		name        string
		settings    map[string]string
		wantErrPart string
		wantBase    string
		wantMaxAtt  int
	}{
		{
			name:        "whitespace account_sid rejected",
			settings:    map[string]string{cfgAccountSID: "   ", cfgAuthToken: "tok", cfgFrom: "+1555"},
			wantErrPart: "account_sid and auth_token are required",
		},
		{
			name:        "missing auth_token rejected",
			settings:    map[string]string{cfgAccountSID: "AC123", cfgFrom: "+1555"},
			wantErrPart: "account_sid and auth_token are required",
		},
		{
			name:        "missing both sender fields rejected",
			settings:    map[string]string{cfgAccountSID: "AC123", cfgAuthToken: "tok"},
			wantErrPart: "one of from or messaging_service_sid is required",
		},
		{
			name: "trims fields and trailing api_base slashes",
			settings: map[string]string{
				cfgAccountSID: "  AC123  ",
				cfgAuthToken:  "secret-tok",
				cfgFrom:       "  +15017122661  ",
				cfgTo:         "  +15558675310  ",
				cfgAPIBase:    "  https://twilio.example.test///  ",
				cfgMaxAtt:     "2",
			},
			wantBase:   "https://twilio.example.test",
			wantMaxAtt: 2,
		},
		{
			name: "messaging_service_sid only",
			settings: map[string]string{
				cfgAccountSID: "AC123",
				cfgAuthToken:  "secret-tok",
				cfgMsgService: "  MG999  ",
			},
			wantBase:   defaultAPIBase,
			wantMaxAtt: defaultMaxAttempts,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := New()
			err := o.Open(context.Background(), sdk.Config{Settings: tc.settings})
			if tc.wantErrPart != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrPart) {
					t.Fatalf("Open() error = %v, want substring %q", err, tc.wantErrPart)
				}
				return
			}
			if err != nil {
				t.Fatalf("Open() unexpected error: %v", err)
			}
			if o.apiBase != tc.wantBase {
				t.Errorf("apiBase = %q, want %q", o.apiBase, tc.wantBase)
			}
			if o.maxAtt != tc.wantMaxAtt {
				t.Errorf("maxAtt = %d, want %d", o.maxAtt, tc.wantMaxAtt)
			}
			wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(o.accountSID+":"+tc.settings[cfgAuthToken]))
			if o.authHeader != wantAuth {
				t.Errorf("authHeader mismatch")
			}
		})
	}
}

func TestNotifyBeforeOpenAndMissingRecipientP39(t *testing.T) {
	unopened := New()
	if err := unopened.Notify(context.Background(), sdk.Notification{Title: "hi"}); err == nil || !strings.Contains(err.Error(), "before Open") {
		t.Fatalf("Notify before Open error = %v, want before Open", err)
	}

	o := New()
	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgAccountSID: "AC123",
		cfgAuthToken:  "tok",
		cfgFrom:       "+15017122661",
	}}); err != nil {
		t.Fatalf("Open(): %v", err)
	}
	if err := o.Notify(context.Background(), sdk.Notification{Title: "hi", Fields: map[string]string{fieldTo: "   "}}); err == nil || !strings.Contains(err.Error(), "no recipient") {
		t.Fatalf("Notify without recipient error = %v, want no recipient", err)
	}
}

func TestNotifyRecipientOverrideAndHTTPServerP39(t *testing.T) {
	const sid = "AC 123"
	const tok = "p39-super-secret-token"

	var gotPath, gotAuth, gotCT string
	var gotForm url.Values
	statusToReturn := http.StatusCreated

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		gotForm, _ = url.ParseQuery(string(b))
		w.WriteHeader(statusToReturn)
		_, _ = w.Write([]byte(`{"sid":"SM999"}`))
	}))
	defer srv.Close()

	o := New()
	o.doer = srv.Client()
	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgAccountSID: sid,
		cfgAuthToken:  tok,
		cfgFrom:       "+15017122661",
		cfgMsgService: "MG_PRIORITY",
		cfgTo:         "+15550000001",
		cfgAPIBase:    srv.URL,
		cfgMaxAtt:     "1",
	}}); err != nil {
		t.Fatalf("Open(): %v", err)
	}

	err := o.Notify(context.Background(), sdk.Notification{
		Title:  "Alert",
		Body:   "Disk full",
		Fields: map[string]string{fieldTo: "  +15559999999  "},
	})
	if err != nil {
		t.Fatalf("Notify(): %v", err)
	}

	wantPath := "/2010-04-01/Accounts/" + url.PathEscape(sid) + "/Messages.json"
	if gotPath != wantPath {
		t.Errorf("request path = %q, want %q", gotPath, wantPath)
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(sid+":"+tok))
	if gotAuth != wantAuth {
		t.Errorf("Authorization header mismatch")
	}
	if gotCT != "application/x-www-form-urlencoded" {
		t.Errorf("Content-Type = %q, want application/x-www-form-urlencoded", gotCT)
	}
	if gotForm.Get("To") != "+15559999999" {
		t.Errorf("To = %q, want +15559999999", gotForm.Get("To"))
	}
	if gotForm.Get("MessagingServiceSid") != "MG_PRIORITY" || gotForm.Has("From") {
		t.Errorf("expected MessagingServiceSid precedence without From: %v", gotForm)
	}
	if gotForm.Get("Body") != "Alert\nDisk full" {
		t.Errorf("Body = %q, want Alert\\nDisk full", gotForm.Get("Body"))
	}

	// Non-2xx returns wrapped error without leaking token.
	statusToReturn = http.StatusBadRequest
	err = o.Notify(context.Background(), sdk.Notification{Title: "Fail"})
	if err == nil || !strings.Contains(err.Error(), "twilio: send message:") {
		t.Fatalf("Notify(400) error = %v, want wrapped send message error", err)
	}
	if strings.Contains(err.Error(), tok) {
		t.Fatalf("auth token leaked into error: %v", err)
	}
}

func TestMessageTextTableP39(t *testing.T) {
	longASCII := strings.Repeat("a", maxBodyLen+25)
	longUTF8 := strings.Repeat("\u00e9", maxBodyLen+10)

	cases := []struct {
		name     string
		n        sdk.Notification
		want     string
		wantRune int
	}{
		{"title and body", sdk.Notification{Title: "T", Body: "B"}, "T\nB", 3},
		{"title only", sdk.Notification{Title: "OnlyTitle"}, "OnlyTitle", 9},
		{"body only", sdk.Notification{Body: "OnlyBody"}, "OnlyBody", 8},
		{"empty fallback", sdk.Notification{}, "olivares notification", len("olivares notification")},
		{"ascii truncated", sdk.Notification{Body: longASCII}, strings.Repeat("a", maxBodyLen), maxBodyLen},
		{"utf8 truncated by runes", sdk.Notification{Body: longUTF8}, strings.Repeat("\u00e9", maxBodyLen), maxBodyLen},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := messageText(tc.n)
			if got != tc.want {
				t.Errorf("messageText() mismatch (len=%d, want len=%d)", len(got), len(tc.want))
			}
			if utf8.RuneCountInString(got) != tc.wantRune {
				t.Errorf("rune count = %d, want %d", utf8.RuneCountInString(got), tc.wantRune)
			}
			if !utf8.ValidString(got) {
				t.Errorf("messageText() produced invalid UTF-8")
			}
		})
	}
}
