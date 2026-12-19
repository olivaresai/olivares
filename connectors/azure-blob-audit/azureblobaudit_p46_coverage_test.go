// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azureblobaudit

import (
	"context"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestOpenDefaultsAndValidationP46(t *testing.T) {
	s := New()
	if !s.follow {
		t.Error("New().follow = false, want default true")
	}

	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 3 {
		t.Errorf("unexpected descriptor: %+v", desc)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "   "}}); err == nil {
		t.Fatal("Open with blank path must fail")
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            "  /var/log/azure/blob.jsonl  ",
		"follow":          "false",
		"shared_accounts": "SAS, shared-app",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.path != "/var/log/azure/blob.jsonl" || s.follow {
		t.Errorf("opened state = path:%q follow:%v", s.path, s.follow)
	}
	if !s.shared.Has("SAS") || !s.shared.Has("shared-app") {
		t.Error("shared_accounts not parsed as expected")
	}
}

func TestClassifyModeOperationPrecedenceP46(t *testing.T) {
	cases := []struct {
		op   string
		cat  string
		want model.AccessMode
	}{
		{"GetBlob", categoryWrite, model.ModeRead},
		{"GetBlobProperties", categoryDelete, model.ModeRead},
		{"ListBlobs", categoryWrite, model.ModeRead},
		{"PutBlob", categoryRead, model.ModeWrite},
		{"DeleteBlob", categoryRead, model.ModeWrite},
		{"", "", model.ModeUnknown},
		{"CopyBlob", "", model.ModeUnknown},
	}
	for _, tc := range cases {
		if got := classifyMode(tc.op, tc.cat); got != tc.want {
			t.Errorf("classifyMode(%q, %q) = %q, want %q", tc.op, tc.cat, got, tc.want)
		}
	}
}

func TestResolveResourceNormalizationAndSASStrippingP46(t *testing.T) {
	cases := []struct {
		uri      string
		wantKind string
		wantRef  string
		wantOK   bool
	}{
		{
			uri:      "https://storacct.blob.core.windows.net/raw/2026/08/file.parquet?sv=2024-11-04&sig=TOPSECRET",
			wantKind: "azureblob.object",
			wantRef:  "storacct/raw/2026/08/file.parquet",
			wantOK:   true,
		},
		{
			uri:      "https://storacct.blob.core.windows.net/logs/",
			wantKind: "azureblob.container",
			wantRef:  "storacct/logs",
			wantOK:   true,
		},
		{
			uri:      "  storacct.blob.core.windows.net/container/sub/dir/item.json#section  ",
			wantKind: "azureblob.object",
			wantRef:  "storacct/container/sub/dir/item.json",
			wantOK:   true,
		},
		{
			uri:    "https://storacct.blob.core.windows.net",
			wantOK: false,
		},
	}
	for _, tc := range cases {
		kind, ref, ok := resolveResource(tc.uri)
		if ok != tc.wantOK || kind != tc.wantKind || ref != tc.wantRef {
			t.Errorf("resolveResource(%q) = (%q, %q, %v), want (%q, %q, %v)", tc.uri, kind, ref, ok, tc.wantKind, tc.wantRef, tc.wantOK)
		}
		if strings.Contains(ref, "TOPSECRET") || strings.Contains(ref, "?") || strings.Contains(ref, "#") {
			t.Errorf("resolveResource(%q) leaked query/fragment into ref %q", tc.uri, ref)
		}
	}
}

func TestBuildEdgeOriginPrecedenceAndConfidenceP46(t *testing.T) {
	s := &Source{shared: identity.ParseSharedAccounts("shared-sp")}

	t.Run("nested requester appId takes precedence over flat fields and authType", func(t *testing.T) {
		rec := record{
			Time:                   "2026-08-12T08:00:00Z",
			OperationName:          "GetBlob",
			Category:               categoryRead,
			URI:                    "https://prod.blob.core.windows.net/lake/a.csv",
			Identity:               identityBlock{Type: "OAuth", Requester: requesterBlock{AppID: "nested-sp"}},
			RequesterAppIDFlat:     "flat-sp",
			AuthenticationTypeFlat: "SAS",
		}
		edge, ok := s.buildEdge(rec)
		if !ok {
			t.Fatal("expected ok=true")
		}
		if edge.OriginRef != "nested-sp" || edge.Confidence != model.ConfidenceAttributed {
			t.Errorf("origin=%q conf=%q, want nested-sp / attributed", edge.OriginRef, edge.Confidence)
		}
		if edge.Source != SignalAzureBlobAudit || edge.ToolRef != "GetBlob" || edge.OriginKind != identity.OriginKind {
			t.Errorf("unexpected edge metadata: %+v", edge)
		}
	})

	t.Run("shared requester appId marks confidence approximate", func(t *testing.T) {
		rec := record{
			Time:               "2026-08-12T08:05:00Z",
			OperationName:      "ListBlobs",
			URI:                "https://prod.blob.core.windows.net/lake",
			RequesterAppIDFlat: "shared-sp",
		}
		edge, ok := s.buildEdge(rec)
		if !ok {
			t.Fatal("expected ok=true")
		}
		if edge.OriginRef != "shared-sp" || edge.Confidence != model.ConfidenceApproximate || edge.ResourceKind != "azureblob.container" {
			t.Errorf("unexpected edge: %+v", edge)
		}
	})
}
