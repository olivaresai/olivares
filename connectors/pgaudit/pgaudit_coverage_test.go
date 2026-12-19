// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package pgaudit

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

type covPGAuditSink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *covPGAuditSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestPGAuditDescriptorOpenCloseCoverage(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Errorf("unexpected descriptor: %+v", desc)
	}
	if len(desc.ConfigFields) != 4 {
		t.Errorf("ConfigFields len = %d, want 4", len(desc.ConfigFields))
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}

	t.Run("missing log_path", func(t *testing.T) {
		err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{}})
		if err == nil || !strings.Contains(err.Error(), "log_path is required") {
			t.Fatalf("Open() = %v, want log_path required error", err)
		}
	})

	t.Run("unsupported format", func(t *testing.T) {
		err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{
			"log_path": "/tmp/pg.log",
			"format":   "stderr",
		}})
		if err == nil || !strings.Contains(err.Error(), "unsupported format") {
			t.Fatalf("Open() = %v, want unsupported format error", err)
		}
	})

	t.Run("case-insensitive jsonlog format", func(t *testing.T) {
		src := New()
		err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"log_path": "/tmp/pg.json",
			"format":   " JSONLOG ",
			"follow":   "false",
		}})
		if err != nil {
			t.Fatalf("Open() = %v", err)
		}
		if src.format != formatJSONLog || src.follow {
			t.Errorf("format=%q follow=%v, want %q / false", src.format, src.follow, formatJSONLog)
		}
	})
}

func TestPGAuditFrameAndMessageHelpersCoverage(t *testing.T) {
	t.Run("frameFromCSV short vs without appName vs with appName", func(t *testing.T) {
		if _, ok := frameFromCSV(make([]string, csvMessageIndex)); ok {
			t.Error("expected ok=false when record has <= csvMessageIndex columns")
		}
		recNoApp := make([]string, csvMessageIndex+1)
		recNoApp[0] = "2026-06-03 10:23:45 UTC"
		recNoApp[1] = "alice"
		recNoApp[2] = "prod"
		recNoApp[csvMessageIndex] = "AUDIT: SESSION,1,1,READ,SELECT,TABLE,public.t"
		fr, ok := frameFromCSV(recNoApp)
		if !ok || fr.user != "alice" || fr.database != "prod" || fr.appName != "" {
			t.Errorf("frameFromCSV(no app) = (%+v, %v)", fr, ok)
		}

		recWithApp := make([]string, csvAppNameIndex+1)
		copy(recWithApp, recNoApp)
		recWithApp[csvAppNameIndex] = "billing-agent"
		fr2, ok := frameFromCSV(recWithApp)
		if !ok || fr2.appName != "billing-agent" {
			t.Errorf("frameFromCSV(with app) = (%+v, %v)", fr2, ok)
		}
	})

	t.Run("frameFromJSON invalid vs valid", func(t *testing.T) {
		if _, ok := frameFromJSON([]byte("{invalid")); ok {
			t.Error("expected ok=false for invalid JSON")
		}
		fr, ok := frameFromJSON([]byte(`{"timestamp":"2026-06-03T10:23:45Z","user":"bob","dbname":"app","application_name":"worker","message":"AUDIT: x"}`))
		if !ok || fr.user != "bob" || fr.database != "app" || fr.appName != "worker" || fr.message != "AUDIT: x" {
			t.Errorf("frameFromJSON(valid) = (%+v, %v)", fr, ok)
		}
	})

	t.Run("parseAuditMessage malformed CSV quote", func(t *testing.T) {
		if _, ok := parseAuditMessage(`AUDIT: SESSION,1,1,READ,SELECT,TABLE,"unterminated`); ok {
			t.Error("expected ok=false for malformed CSV quote")
		}
	})

	t.Run("parseTimestamp numeric offset normalized to UTC", func(t *testing.T) {
		got, ok := parseTimestamp("2026-06-03 12:23:45+02")
		want := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
		if !ok || !got.Equal(want) || got.Location() != time.UTC {
			t.Errorf("parseTimestamp(+02) = (%v, %v), want %v UTC", got, ok, want)
		}
	})
}

func TestPGAuditBuildEdgeAndGatherCSVEdgeCasesCoverage(t *testing.T) {
	s := &Source{shared: identity.ParseSharedAccounts("shared-app,shared-role")}

	t.Run("buildEdge skips non-emittable frames", func(t *testing.T) {
		skips := []struct {
			name string
			fr   frame
		}{
			{"non-audit", frame{timestamp: "2026-06-03 10:23:45 UTC", user: "u", message: "LOG: ok"}},
			{"skipped class ROLE", frame{timestamp: "2026-06-03 10:23:45 UTC", user: "u", message: "AUDIT: SESSION,1,1,ROLE,GRANT,ROLE,r,GRANT,none"}},
			{"empty objName", frame{timestamp: "2026-06-03 10:23:45 UTC", user: "u", message: "AUDIT: SESSION,1,1,READ,SELECT,TABLE,,SELECT,none"}},
			{"bad timestamp", frame{timestamp: "2026-06-03 10:23:45 EDT", user: "u", message: "AUDIT: SESSION,1,1,READ,SELECT,TABLE,public.t,SELECT,none"}},
			{"no user and no appName", frame{timestamp: "2026-06-03 10:23:45 UTC", message: "AUDIT: SESSION,1,1,READ,SELECT,TABLE,public.t,SELECT,none"}},
		}
		for _, tc := range skips {
			t.Run(tc.name, func(t *testing.T) {
				if _, ok := s.buildEdge(tc.fr); ok {
					t.Errorf("expected ok=false for %+v", tc.fr)
				}
			})
		}
	})

	t.Run("buildEdge shared appName falls back to user with approximate confidence and empty db", func(t *testing.T) {
		edge, ok := s.buildEdge(frame{
			timestamp: "2026-06-03 10:23:45 UTC",
			user:      "dedicated_user",
			database:  "",
			appName:   "shared-app",
			message:   "AUDIT: SESSION,1,1,FUNCTION,EXECUTE,FUNCTION,public.calc,SELECT public.calc(),none",
		})
		if !ok {
			t.Fatal("expected ok=true")
		}
		if edge.OriginRef != "dedicated_user" || edge.Confidence != model.ConfidenceApproximate {
			t.Errorf("origin=%q conf=%q, want dedicated_user / approximate", edge.OriginRef, edge.Confidence)
		}
		if edge.ResourceKind != "postgres.function" || edge.ResourceRef != "public.calc" || edge.Mode != model.ModeUnknown {
			t.Errorf("unexpected resource/mode: %+v", edge)
		}
	})

	t.Run("gatherCSV skips malformed CSV rows and propagates sink and context errors", func(t *testing.T) {
		dir := t.TempDir()
		logPath := filepath.Join(dir, "pg.csv")
		validRow := make([]string, csvAppNameIndex+1)
		validRow[0] = "2026-06-03 10:23:45 UTC"
		validRow[1] = "alice"
		validRow[2] = "sales"
		validRow[csvMessageIndex] = `"AUDIT: SESSION,1,1,READ,SELECT,TABLE,public.orders,SELECT 1,none"`
		validRow[csvAppNameIndex] = "order-agent"
		content := "bad\"quote,line\nshort,row\n" + strings.Join(validRow, ",") + "\n"
		if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		src := New()
		if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"log_path": logPath, "format": "csvlog"}}); err != nil {
			t.Fatal(err)
		}

		sink := &covPGAuditSink{}
		if err := src.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather() = %v", err)
		}
		if len(sink.edges) != 1 || sink.edges[0].OriginRef != "order-agent" || sink.edges[0].ResourceRef != "sales.public.orders" {
			t.Fatalf("unexpected edges: %+v", sink.edges)
		}

		// Sink error propagates.
		wantErr := errors.New("emit failed")
		if err := src.Gather(context.Background(), &covPGAuditSink{err: wantErr}); !errors.Is(err, wantErr) {
			t.Fatalf("Gather(err sink) = %v, want %v", err, wantErr)
		}

		// Canceled context aborts.
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := src.Gather(ctx, &covPGAuditSink{}); err == nil {
			t.Fatal("Gather(canceled) = nil, want error")
		}

		// Missing file returns error.
		srcMissing := New()
		if err := srcMissing.Open(context.Background(), sdk.Config{Settings: map[string]string{"log_path": filepath.Join(dir, "missing.csv")}}); err != nil {
			t.Fatal(err)
		}
		if err := srcMissing.Gather(context.Background(), &covPGAuditSink{}); err == nil {
			t.Fatal("Gather(missing) = nil, want error")
		}
	})
}
