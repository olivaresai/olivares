// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gcpaudit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk/model"
)

type p26TokenSource struct{}

func (p26TokenSource) token(context.Context) (string, error) { return "test-token", nil }

type p26Sink struct {
	obs []model.Observation
}

func (s *p26Sink) Emit(_ context.Context, obs model.Observation) error {
	s.obs = append(s.obs, obs)
	return nil
}

func TestParseTimeAndMapEntryP26(t *testing.T) {
	if ts, ok := parseTime(" 2026-07-01T12:30:00Z "); !ok || ts.Location() != time.UTC {
		t.Fatalf("parseTime(RFC3339) = (%v, %v)", ts, ok)
	}
	if ts, ok := parseTime("2026-07-01T12:30:00.123456789+02:00"); !ok || ts.Location() != time.UTC || ts.Hour() != 10 {
		t.Fatalf("parseTime(RFC3339Nano) = (%v, %v)", ts, ok)
	}
	if _, ok := parseTime("invalid"); ok {
		t.Fatal("parseTime(invalid) should return false")
	}

	src := &Source{
		cfg: config{
			shared: identity.NewSharedSet([]string{"shared-sa@example.iam.gserviceaccount.com"}),
		},
	}

	base := logEntry{
		LogName:   "projects/p1/logs/cloudaudit.googleapis.com%2Factivity",
		Timestamp: "2026-07-01T12:00:00Z",
		ProtoPayload: auditProtoPayload{
			ServiceName:        "iam.googleapis.com",
			MethodName:         "google.iam.admin.v1.CreateServiceAccount",
			AuthenticationInfo: authenticationInfo{PrincipalEmail: "alice@example.com"},
		},
	}
	edge, ok := src.mapEntry(base)
	if !ok {
		t.Fatal("expected valid admin activity entry to map")
	}
	if edge.OriginRef != "alice@example.com" || edge.ResourceRef != "iam.googleapis.com:google."+"iam.admin.v1.CreateServiceAccount" || edge.Confidence != model.ConfidenceAttributed {
		t.Fatalf("unexpected mapped edge: %+v", edge)
	}

	sharedEntry := base
	sharedEntry.ProtoPayload.AuthenticationInfo.PrincipalEmail = "shared-sa@example.iam.gserviceaccount.com"
	sharedEdge, ok := src.mapEntry(sharedEntry)
	if !ok || sharedEdge.Confidence != model.ConfidenceApproximate {
		t.Fatalf("expected approximate confidence for shared principal, got ok=%v edge=%+v", ok, sharedEdge)
	}

	skips := []struct {
		name string
		mod  func(*logEntry)
	}{
		{"system event", func(e *logEntry) { e.LogName = "projects/p1/logs/cloudaudit.googleapis.com%2Fsystem_event" }},
		{"policy denied", func(e *logEntry) { e.LogName = "projects/p1/logs/cloudaudit.googleapis.com%2Fpolicy" }},
		{"empty principal", func(e *logEntry) { e.ProtoPayload.AuthenticationInfo.PrincipalEmail = "  " }},
		{"empty service", func(e *logEntry) { e.ProtoPayload.ServiceName = "" }},
		{"empty method", func(e *logEntry) { e.ProtoPayload.MethodName = "" }},
		{"bad timestamp", func(e *logEntry) { e.Timestamp = "nope" }},
	}
	for _, tc := range skips {
		t.Run(tc.name, func(t *testing.T) {
			e := base
			tc.mod(&e)
			if _, ok := src.mapEntry(e); ok {
				t.Fatalf("expected entry %q to be skipped", tc.name)
			}
		})
	}
}

func TestInventoryHelpersIsActiveAndSortEdgesP26(t *testing.T) {
	if !isActive("") || !isActive("ACTIVE") || !isActive(" active ") {
		t.Fatal("expected empty and ACTIVE states to be active")
	}
	if isActive("DELETE_REQUESTED") || isActive("DELETED") {
		t.Fatal("expected deleted states to be inactive")
	}

	edges := []model.EdgeObservation{
		{ResourceKind: "project", ResourceRef: "p-b", OriginRef: "org-2"},
		{ResourceKind: "folder", ResourceRef: "folders/1", OriginRef: "org-1"},
		{ResourceKind: "project", ResourceRef: "p-a", OriginRef: "org-2"},
		{ResourceKind: "project", ResourceRef: "p-a", OriginRef: "org-1"},
	}
	sortEdges(edges)
	if edges[0].ResourceKind != "folder" || edges[1].ResourceRef != "p-a" || edges[1].OriginRef != "org-1" || edges[2].OriginRef != "org-2" || edges[3].ResourceRef != "p-b" {
		t.Fatalf("unexpected sortEdges order: %+v", edges)
	}
}

func TestCollectHierarchyAndGatherAuditPaginationP26(t *testing.T) {
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	t.Run("no org configured returns empty hierarchy", func(t *testing.T) {
		src := &Source{cfg: config{}}
		edges, projects, trunc, err := src.collectHierarchy(context.Background(), at)
		if err != nil || len(edges) != 0 || len(projects) != 0 || trunc {
			t.Fatalf("unexpected empty hierarchy result: edges=%v projects=%v trunc=%v err=%v", edges, projects, trunc, err)
		}
	})

	t.Run("org hierarchy walk with inactive filter and truncation", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			parent := r.URL.Query().Get("parent")
			switch r.URL.Path {
			case "/v3/folders":
				if parent == "organizations/123" {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"folders": []crmFolder{
							{Name: "folders/10", Parent: parent, State: "ACTIVE"},
							{Name: "folders/11", Parent: parent, State: "DELETE_REQUESTED"},
						},
						"nextPageToken": "more-folders",
					})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"folders": []crmFolder{}})
			case "/v3/projects":
				if parent == "folders/10" {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"projects": []crmProject{
							{ProjectID: "proj-live", Parent: parent, State: "ACTIVE"},
							{ProjectID: "proj-dead", Parent: parent, State: "DELETE_REQUESTED"},
						},
					})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"projects": []crmProject{}})
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		src := &Source{
			client: srv.Client(),
			cfg: config{
				tokens:      p26TokenSource{},
				orgID:       "123",
				crmEndpoint: srv.URL,
				maxPages:    1,
			},
		}
		edges, projects, trunc, err := src.collectHierarchy(context.Background(), at)
		if err != nil {
			t.Fatalf("collectHierarchy: %v", err)
		}
		if !trunc {
			t.Fatal("expected trunc=true when maxPages=1 and nextPageToken is non-empty")
		}
		if len(projects) != 1 || projects[0] != "proj-live" {
			t.Fatalf("projects = %v, want [proj-live]", projects)
		}
		if len(edges) != 2 {
			t.Fatalf("len(edges) = %d, want 2 (1 folder + 1 project): %+v", len(edges), edges)
		}
	})

	t.Run("gatherAudit emits coverage finding when maxPages exhausted", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v2/entries:list" {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"entries": []logEntry{
					{
						LogName:   "projects/p1/logs/cloudaudit.googleapis.com%2Fdata_access",
						Timestamp: "2026-07-01T11:55:00Z",
						ProtoPayload: auditProtoPayload{
							ServiceName:        "storage.googleapis.com",
							MethodName:         "storage.objects.get",
							AuthenticationInfo: authenticationInfo{PrincipalEmail: "bob@example.com"},
						},
					},
				},
				"nextPageToken": "page-2",
			})
		}))
		defer srv.Close()

		src := &Source{
			client: srv.Client(),
			cfg: config{
				tokens:          p26TokenSource{},
				projects:        []string{"p1"},
				loggingEndpoint: srv.URL,
				logFilter:       auditTypeFilter,
				lookback:        time.Hour,
				maxEvents:       10,
				maxPages:        1,
			},
		}
		sink := &p26Sink{}
		if err := src.gatherAudit(context.Background(), sink, at); err != nil {
			t.Fatalf("gatherAudit: %v", err)
		}
		if len(sink.obs) != 2 {
			t.Fatalf("expected 1 edge + 1 coverage finding, got %d: %+v", len(sink.obs), sink.obs)
		}
		if _, ok := sink.obs[0].(model.EdgeObservation); !ok {
			t.Fatalf("expected first observation to be EdgeObservation, got %T", sink.obs[0])
		}
		if f, ok := sink.obs[1].(model.FindingReport); !ok || f.Kind != "health" || !strings.Contains(f.Title, "max_pages") {
			t.Fatalf("expected second observation to be partial coverage health FindingReport, got %+v", sink.obs[1])
		}
	})
}
