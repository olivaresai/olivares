// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestParseToolAndResourceUIMetaP41(t *testing.T) {
	// Empty and malformed tool _meta yield zero values.
	if ui, flat := parseToolUIMeta(nil); ui.ResourceURI != "" || len(ui.Visibility) != 0 || flat {
		t.Fatalf("nil raw: got (%+v, %v), want zero", ui, flat)
	}
	if ui, flat := parseToolUIMeta(json.RawMessage(`{not-json`)); ui.ResourceURI != "" || flat {
		t.Fatalf("malformed raw: got (%+v, %v), want zero", ui, flat)
	}

	// Deprecated flat key alone populates ResourceURI and sets flatKey=true.
	flatRaw := json.RawMessage(`{"ui/resourceUri":"ui://legacy/view"}`)
	ui, flat := parseToolUIMeta(flatRaw)
	if !flat || ui.ResourceURI != "ui://legacy/view" {
		t.Fatalf("flat key: got (%+v, %v)", ui, flat)
	}

	// Nested _meta.ui.resourceUri overrides flat key while preserving flatKey=true.
	bothRaw := json.RawMessage(`{"ui/resourceUri":"ui://legacy/view","ui":{"resourceUri":"ui://ga/view","visibility":["app"]}}`)
	ui, flat = parseToolUIMeta(bothRaw)
	if !flat || ui.ResourceURI != "ui://ga/view" || !reflect.DeepEqual(ui.Visibility, []string{"app"}) {
		t.Fatalf("nested override: got (%+v, %v)", ui, flat)
	}

	// parseResourceUIMeta: empty, malformed, and populated CSP + permissions.
	if r := parseResourceUIMeta(nil); r.CSP != nil || r.Permissions != nil {
		t.Fatalf("nil resource meta: got %+v", r)
	}
	if r := parseResourceUIMeta(json.RawMessage(`{"other":1}`)); r.CSP != nil || r.Permissions != nil {
		t.Fatalf("missing ui block: got %+v", r)
	}
	resRaw := json.RawMessage(`{"ui":{"csp":{"connectDomains":["*"],"frameDomains":["https://a.example"]},"permissions":{"camera":true,"clipboardWrite":true}}}`)
	resMeta := parseResourceUIMeta(resRaw)
	if resMeta.CSP == nil || !reflect.DeepEqual(resMeta.CSP.ConnectDomains, []string{"*"}) {
		t.Fatalf("unexpected CSP: %+v", resMeta.CSP)
	}
	if resMeta.Permissions == nil || !resMeta.Permissions.Camera || !resMeta.Permissions.ClipboardWrite || resMeta.Permissions.Microphone {
		t.Fatalf("unexpected permissions: %+v", resMeta.Permissions)
	}
}

func TestAppOnlyAndSchemeHelpersP41(t *testing.T) {
	if appOnly(nil) {
		t.Fatalf("nil visibility should default to model+app (not appOnly)")
	}
	if appOnly([]string{"model", "app"}) {
		t.Fatalf("model+app visibility should not be appOnly")
	}
	if !appOnly([]string{"app"}) {
		t.Fatalf("[app] visibility must be appOnly")
	}

	// mimeIsApp: whitespace-tolerant around profile parameter, case-insensitive.
	for _, good := range []string{
		"text/html;profile=mcp-app",
		"  TEXT/HTML; profile=mcp-app  ",
		"text/html; profile = mcp-app",
	} {
		if !mimeIsApp(good) {
			t.Errorf("mimeIsApp(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{"", "text/html", "text/html+mcp", "application/json"} {
		if mimeIsApp(bad) {
			t.Errorf("mimeIsApp(%q) = true, want false", bad)
		}
	}

	// hasUIScheme: RFC 3986 case-insensitive scheme matching.
	for _, good := range []string{"ui://app/index", "UI://app/index", "Ui://x"} {
		if !hasUIScheme(good) {
			t.Errorf("hasUIScheme(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{"", "ui:", "http://example.com", "myui://x"} {
		if hasUIScheme(bad) {
			t.Errorf("hasUIScheme(%q) = true, want false", bad)
		}
	}

	if q := quoteURI("ui://dash/view"); q != `"ui://dash/view"` {
		t.Errorf("quoteURI = %s, want %q", q, "ui://dash/view")
	}

	gotStrKeys := sortedKeysOf(map[string]string{"b": "1", "a": "2", "c": "3"})
	if !reflect.DeepEqual(gotStrKeys, []string{"a", "b", "c"}) {
		t.Errorf("sortedKeysOf = %v", gotStrKeys)
	}
	gotBoolKeys := sortedBoolKeys(map[string]bool{"z": true, "m": false, "a": true})
	if !reflect.DeepEqual(gotBoolKeys, []string{"a", "m", "z"}) {
		t.Errorf("sortedBoolKeys = %v", gotBoolKeys)
	}
}

func TestUIResourceFindingsP41(t *testing.T) {
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)

	// Conformant resource with no wildcards or permissions produces zero findings.
	clean := Resource{
		URI:      "ui://app/clean",
		MimeType: appMimeType,
		Meta:     json.RawMessage(`{"ui":{"csp":{"connectDomains":["https://api.example"]}}}`),
	}
	if fs := uiResourceFindings("srv1", clean, now); len(fs) != 0 {
		t.Fatalf("clean resource produced %d findings: %+v", len(fs), fs)
	}

	// Pre-GA mimeType + wildcard CSP fields + sensitive permissions.
	preGA := Resource{
		URI:      "ui://app/legacy",
		MimeType: preGAMimeType,
		Meta: json.RawMessage(`{
			"ui": {
				"csp": {
					"connectDomains": ["*"],
					"resourceDomains": [" * "],
					"frameDomains": ["*"],
					"baseUriDomains": ["*"]
				},
				"permissions": {
					"camera": true,
					"microphone": true,
					"geolocation": true,
					"clipboardWrite": true
				}
			}
		}`),
	}
	fs := uiResourceFindings("srv1", preGA, now)
	// 1 pre-GA mime + 4 wildcard CSP + 1 sensitive permissions = 6 findings.
	if len(fs) != 6 {
		t.Fatalf("expected 6 findings, got %d: %+v", len(fs), fs)
	}
	if fs[0].Severity != model.SeverityMedium || !strings.Contains(fs[0].Title, "text/html+mcp") {
		t.Errorf("unexpected first finding: %+v", fs[0])
	}
	last := fs[len(fs)-1]
	if last.Severity != model.SeverityInfo || !strings.Contains(last.Title, "[camera,microphone,geolocation,clipboardWrite]") {
		t.Errorf("unexpected permission finding: %+v", last)
	}

	// Bad mimeType triggers Medium finding.
	badMime := Resource{URI: "ui://app/plain", MimeType: "text/plain"}
	badFs := uiResourceFindings("srv1", badMime, now)
	if len(badFs) != 1 || badFs[0].Severity != model.SeverityMedium {
		t.Fatalf("expected 1 Medium bad-mime finding, got %+v", badFs)
	}
}

func TestNewAppSetAndConsentStoreP41(t *testing.T) {
	// Empty policies returns (nil, nil) and nil appSet denies all resolves.
	as, err := newAppSet(nil)
	if err != nil || as != nil {
		t.Fatalf("newAppSet(nil) = (%v, %v), want (nil, nil)", as, err)
	}
	if _, ok := as.resolve("ui://any"); ok {
		t.Fatalf("nil appSet must deny resolve")
	}

	// Non-ui:// scheme fails closed.
	if _, err := newAppSet([]UITemplatePolicy{{URI: "https://example.com/app"}}); err == nil {
		t.Fatalf("expected error for non-ui:// scheme")
	}
	// Uppercase UI:// is rejected because canonical inventory requires lowercase ui://.
	if _, err := newAppSet([]UITemplatePolicy{{URI: "UI://app/one"}}); err == nil {
		t.Fatalf("expected error for uppercase UI:// scheme")
	}

	// Duplicate URI after whitespace trimming fails.
	if _, err := newAppSet([]UITemplatePolicy{
		{URI: "ui://app/one"},
		{URI: "  ui://app/one  "},
	}); err == nil {
		t.Fatalf("expected error for duplicate ui template policy")
	}

	// Valid policy set resolves trimmed URI and denies undeclared URIs.
	as, err = newAppSet([]UITemplatePolicy{
		{URI: "  ui://app/dashboard  ", RequireConsent: true},
	})
	if err != nil || as == nil {
		t.Fatalf("newAppSet valid failed: (%v, %v)", as, err)
	}
	p, ok := as.resolve("ui://app/dashboard")
	if !ok || p.URI != "ui://app/dashboard" || !p.RequireConsent {
		t.Fatalf("resolve declared: got (%+v, %v)", p, ok)
	}
	if _, ok := as.resolve("ui://app/other"); ok {
		t.Fatalf("resolve undeclared must return false")
	}

	// denyConsentStore always denies without error.
	granted, err := (denyConsentStore{}).Granted(context.Background(), "https://auth.example", "alice", "ui://app/dashboard")
	if err != nil || granted {
		t.Fatalf("denyConsentStore.Granted = (%v, %v), want (false, nil)", granted, err)
	}
}
