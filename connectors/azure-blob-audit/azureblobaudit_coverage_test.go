// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azureblobaudit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type covBlobSink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *covBlobSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestAzureBlobAuditParseHelpersEdgeCasesCoverage(t *testing.T) {
	t.Run("recordFromJSON invalid vs valid", func(t *testing.T) {
		if _, ok := recordFromJSON([]byte("{not-json")); ok {
			t.Error("expected ok=false for invalid JSON")
		}
		rec, ok := recordFromJSON([]byte(`{"time":"2026-06-03T10:00:00Z","operationName":"GetBlob","uri":"https://acct.blob.core.windows.net/c/b","authenticationType":"SAS","requesterAppId":"app-flat"}`))
		if !ok {
			t.Fatal("expected ok=true for valid JSON")
		}
		if rec.requesterAppID() != "app-flat" || rec.authType() != "SAS" {
			t.Errorf("requesterAppID=%q authType=%q, want app-flat / SAS", rec.requesterAppID(), rec.authType())
		}
	})

	t.Run("authType prefers nested identity.type over flat", func(t *testing.T) {
		rec := record{
			Identity:               identityBlock{Type: "OAuth"},
			AuthenticationTypeFlat: "AccountKey",
		}
		if got := rec.authType(); got != "OAuth" {
			t.Errorf("authType() = %q, want OAuth", got)
		}
	})

	t.Run("resolveResource edge cases", func(t *testing.T) {
		cases := []struct {
			uri      string
			wantKind string
			wantRef  string
			wantOK   bool
		}{
			{"", "", "", false},
			{"   ", "", "", false},
			{"https:///container/blob", "", "", false},
			{"https://.blob.core.windows.net/container/blob", "", "", false},
			{"https://acct.blob.core.windows.net/", "", "", false},
			{"https://acct.blob.core.windows.net/?comp=list", "", "", false},
			{"acct.blob.core.windows.net/logs/2026/a.json#frag", "azureblob.object", "acct/logs/2026/a.json", true},
			{"https://acct.blob.core.windows.net/logs?sv=2024&sig=secret", "azure" + "blob.container", "acct/logs", true},
		}
		for _, tc := range cases {
			kind, ref, ok := resolveResource(tc.uri)
			if ok != tc.wantOK || kind != tc.wantKind || ref != tc.wantRef {
				t.Errorf("resolveResource(%q) = (%q, %q, %v), want (%q, %q, %v)", tc.uri, kind, ref, ok, tc.wantKind, tc.wantRef, tc.wantOK)
			}
		}
	})

	t.Run("classifyMode category fallbacks and unknown", func(t *testing.T) {
		cases := []struct {
			op, cat string
			want    model.AccessMode
		}{
			{"PutBlock", "", model.ModeWrite},
			{"PutBlockList", "", model.ModeWrite},
			{"SetBlobMetadata", "", model.ModeWrite},
			{"DeleteBlob", "", model.ModeWrite},
			{"CustomOp", categoryRead, model.ModeRead},
			{"CustomOp", categoryWrite, model.ModeWrite},
			{"CustomOp", categoryDelete, model.ModeWrite},
			{"CustomOp", "OtherCategory", model.ModeUnknown},
		}
		for _, tc := range cases {
			if got := classifyMode(tc.op, tc.cat); got != tc.want {
				t.Errorf("classifyMode(%q, %q) = %q, want %q", tc.op, tc.cat, got, tc.want)
			}
		}
	})

	t.Run("firstNonEmpty", func(t *testing.T) {
		if got := firstNonEmpty("", "a", "b"); got != "a" {
			t.Errorf("firstNonEmpty = %q, want a", got)
		}
		if got := firstNonEmpty("", ""); got != "" {
			t.Errorf("firstNonEmpty = %q, want empty", got)
		}
	})

	t.Run("parseTime offset normalized to UTC", func(t *testing.T) {
		got, ok := parseTime("  2026-06-03T12:00:00.1234567+02:00  ")
		want := time.Date(2026, 6, 3, 10, 0, 0, 123456700, time.UTC)
		if !ok || !got.Equal(want) || got.Location() != time.UTC {
			t.Errorf("parseTime = (%v, %v), want %v UTC", got, ok, want)
		}
	})
}

func TestAzureBlobAuditBuildEdgeAndGatherErrorsCoverage(t *testing.T) {
	s := &Source{shared: identity.ParseSharedAccounts("AccountKey")}

	t.Run("Close returns nil", func(t *testing.T) {
		if err := s.Close(context.Background()); err != nil {
			t.Errorf("Close() = %v, want nil", err)
		}
	})

	t.Run("buildEdge skips invalid timestamp, resource, or missing identity", func(t *testing.T) {
		skips := []record{
			{Time: "bad", URI: "https://a.blob.core.windows.net/c/b", AuthenticationTypeFlat: "SAS"},
			{Time: "2026-06-03T10:00:00Z", URI: "https://a.blob.core.windows.net/", AuthenticationTypeFlat: "SAS"},
			{Time: "2026-06-03T10:00:00Z", URI: "https://a.blob.core.windows.net/c/b"},
		}
		for i, r := range skips {
			if _, ok := s.buildEdge(r); ok {
				t.Errorf("case %d: expected ok=false", i)
			}
		}
	})

	t.Run("buildEdge falls back to authType and marks shared approximate", func(t *testing.T) {
		edge, ok := s.buildEdge(record{
			Time:                   "2026-06-03T10:00:00Z",
			OperationName:          "PutBlob",
			URI:                    "https://acct.blob.core.windows.net/data/out.csv?sig=redacted",
			AuthenticationTypeFlat: "AccountKey",
		})
		if !ok {
			t.Fatal("expected ok=true")
		}
		if edge.OriginRef != "AccountKey" || edge.Confidence != model.ConfidenceApproximate || edge.ResourceRef != "acct/data/out.csv" || edge.Mode != model.ModeWrite {
			t.Errorf("unexpected edge: %+v", edge)
		}
	})

	t.Run("Gather skips invalid JSON lines and propagates sink error", func(t *testing.T) {
		dir := t.TempDir()
		logPath := filepath.Join(dir, "blob.jsonl")
		lines := strings.Join([]string{
			"{bad-json",
			`{"time":"2026-06-03T10:00:00Z","operationName":"GetBlob","uri":"https://acct.blob.core.windows.net/c/f.txt","identity":{"type":"OAuth","requester":{"appId":"app-1"}}}`,
		}, "\n") + "\n"
		if err := os.WriteFile(logPath, []byte(lines), 0o600); err != nil {
			t.Fatal(err)
		}

		src := New()
		if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"path":   logPath,
			"follow": "false",
		}}); err != nil {
			t.Fatal(err)
		}

		sink := &covBlobSink{}
		if err := src.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather() = %v", err)
		}
		if len(sink.edges) != 1 || sink.edges[0].OriginRef != "app-1" {
			t.Fatalf("unexpected edges: %+v", sink.edges)
		}

		wantErr := errors.New("sink failed")
		if err := src.Gather(context.Background(), &covBlobSink{err: wantErr}); !errors.Is(err, wantErr) {
			t.Fatalf("Gather(err sink) = %v, want %v", err, wantErr)
		}
	})
}
