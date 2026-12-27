// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk"
)

const refusedDocumentKind = "refused-by-vendor"

// refusedSource is a document source whose vendor refuses it at Open or at List.
type refusedSource struct{ open, list error }

func (refusedSource) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{Name: "olivares." + refusedDocumentKind, ConfigFields: []sdk.ConfigField{{Key: "credential_ref", Secret: true}}}
}
func (refusedSource) Kind() contentsource.ContentClass         { return contentsource.ClassDocument }
func (s refusedSource) Open(context.Context, sdk.Config) error { return s.open }
func (s refusedSource) List(context.Context, string) ([]contentsource.DocRef, string, error) {
	return nil, "", s.list
}
func (refusedSource) Fetch(context.Context, string) (contentsource.Document, error) {
	return contentsource.Document{}, contentsource.ErrSkipDocument
}
func (refusedSource) Close(context.Context) error { return nil }

func withDocumentSource(t *testing.T, src contentsource.Source) {
	t.Helper()
	withoutEditionRouteGate(t)
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	thisEdition.contentSource = func(kind string) (contentsource.Source, bool) {
		if kind == refusedDocumentKind {
			return src, true
		}
		return nil, false
	}
}

// A person who tests a document source is told what the vendor answered. Every other error of
// a connector ran with the credential and stays out of the answer.
func TestDocumentSourceTestSaysWhatTheVendorRefused(t *testing.T) {
	refusal := fmt.Errorf("acme: list: %w", &contentsource.PublicError{Text: "Acme refused the sign-in (HTTP 400): invalid_grant"})
	private := errors.New(`acme: Get "https://acme.example/?key=live-credential": connection refused`)
	for name, tc := range map[string]struct {
		src   refusedSource
		shown bool
	}{
		"refused at open": {refusedSource{open: refusal}, true},
		"refused at list": {refusedSource{list: refusal}, true},
		"another at open": {refusedSource{open: private}, false},
		"another at list": {refusedSource{list: private}, false},
	} {
		t.Run(name, func(t *testing.T) {
			withDocumentSource(t, tc.src)
			sr, _, _ := newOnboardHarness(t)
			_, err := sr.PreviewConnector(context.Background(), recAdmin(),
				api.ConnectorOnboardInput{Name: "x", Kind: refusedDocumentKind, Tenant: "acme"})
			if !errors.Is(err, api.ErrConnectorTestFailed) {
				t.Fatalf("test = %v, want ErrConnectorTestFailed", err)
			}
			if shown := strings.Contains(err.Error(), "invalid_grant"); shown != tc.shown {
				t.Errorf("answer = %q; vendor's reason shown = %v, want %v", err, shown, tc.shown)
			}
			if strings.Contains(err.Error(), "live-credential") {
				t.Errorf("the answer holds the connector's own error: %q", err)
			}
		})
	}
}

// `sources test` reaches a document source as the console's test does.
func TestSourcesTestReadsADocumentSource(t *testing.T) {
	dir := initialisedDataDir(t)
	prepareCompositionTestBoot(t)
	test := func(kind string, args ...string) (string, error) {
		return runCLI(t, append([]string{"sources", "test", "--data-dir", dir, "--name", "docs", "--kind", kind,
			"--tenant", planTenantA, "-o", "json"}, args...)...)
	}
	t.Run("answers", func(t *testing.T) {
		withoutEditionRouteGate(t)
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "policy.md"), []byte("# Policy\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := test("fscontent", "--config", "root="+root); err != nil || !strings.Contains(out, `"answered": true`) || !strings.Contains(out, `"contacted": true`) {
			t.Fatalf("sources test = %v\n%s, want answered=true and contacted=true", err, out)
		}
	})
	// Left in export mode with no exported file, the connector opens empty: that is no answer.
	t.Run("says when no setting names what to read", func(t *testing.T) {
		withoutEditionRouteGate(t)
		out, err := test("notion")
		if err != nil || !strings.Contains(out, `"answered": true`) || !strings.Contains(out, `"contacted": false`) ||
			!strings.Contains(out, `"reason": "mode is not live, and export_path is not set"`) {
			t.Fatalf("sources test = %v\n%s, want exit 0, contacted=false and the missing setting", err, out)
		}
	})
	t.Run("says what the vendor refused", func(t *testing.T) {
		withDocumentSource(t, refusedSource{list: &contentsource.PublicError{Text: "Acme refused the sign-in (HTTP 400): invalid_grant"}})
		out, err := test(refusedDocumentKind)
		if exitcode.From(err) != exitcode.Server || !strings.Contains(out, "Acme refused the sign-in (HTTP 400): invalid_grant") {
			t.Fatalf("sources test = %v (%d)\n%s, want exit 6 and the vendor's reason", err, exitcode.From(err), out)
		}
	})
	t.Run("keeps another error for --show-connector-error", func(t *testing.T) {
		withDocumentSource(t, refusedSource{list: errors.New("dial with live-credential")})
		if out, _ := test(refusedDocumentKind); strings.Contains(out, "live-credential") {
			t.Fatalf("the connector's own error was printed:\n%s", out)
		}
		if out, _ := test(refusedDocumentKind, "--show-connector-error"); !strings.Contains(out, "live-credential") {
			t.Fatalf("--show-connector-error printed no detail:\n%s", out)
		}
	})
}

// Every document connector opens empty when no setting names what to read, and lists nothing. A
// test of such a source must say so, for each kind this build offers.
func TestNothingToReadCoversEveryDocumentKind(t *testing.T) {
	withoutEditionRouteGate(t)
	// The columns are what the database connector asks for in every mode.
	settings := map[string]string{"key_columns": "id", "body_columns": "body"}
	for _, kind := range documentCatalogKinds() {
		t.Run(kind, func(t *testing.T) {
			src, ok := buildContentSource(kind, nil)
			if !ok {
				t.Fatalf("the catalog offers %q and this build has no such connector", kind)
			}
			if err := src.Open(t.Context(), sdk.Config{Settings: settings}); err != nil {
				t.Fatalf("a source with nothing to read must open: %v", err)
			}
			defer func() { _ = src.Close(t.Context()) }()
			if docs, err := previewDocuments(t.Context(), src); err != nil || len(docs) != 0 {
				t.Fatalf("documents = %v, %v; want none", docs, err)
			}
			if nothingToRead(model.SourceDef{Kind: kind, Config: settings}) == "" {
				t.Fatal("the test of this source would say that it answered")
			}
		})
	}
}

func TestNothingToReadNamesTheMissingSetting(t *testing.T) {
	const export = "mode is not live, and export_path is not set"
	for _, tc := range []struct {
		kind   string
		config map[string]string
		want   string
	}{
		{"notion", map[string]string{"mode": "export", "credential_ref": "store:notion"}, export},
		{"notion", map[string]string{"mode": "Live"}, export}, // the connector reads its service only for "live"
		{"notion", map[string]string{"mode": "live"}, ""},
		{"notion", map[string]string{"export_path": "/srv/notion.json"}, ""},
		{"fscontent", map[string]string{"mode": "live"}, "root is not set"},
		{"fscontent", map[string]string{"root": "/srv/docs"}, ""},
		{"pgcontent", nil, export},
		{"pgcontent", map[string]string{"mode": "live", "password_ref": "store:pg"}, "mode is live, and neither dsn nor host is set"},
		{"pgcontent", map[string]string{"mode": "Live", "host": "db.example"}, ""},
		{"pgcontent", map[string]string{"mode": "live", "dsn": "store:pg"}, ""},
	} {
		if got := nothingToRead(model.SourceDef{Kind: tc.kind, Config: tc.config}); got != tc.want {
			t.Errorf("%s %v = %q, want %q", tc.kind, tc.config, got, tc.want)
		}
	}
}
