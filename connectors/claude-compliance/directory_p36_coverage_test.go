// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudecompliance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p36DirSink struct {
	findings []model.FindingReport
}

func (s *p36DirSink) Emit(_ context.Context, obs model.Observation) error {
	if f, ok := obs.(model.FindingReport); ok {
		s.findings = append(s.findings, f)
	}
	return nil
}

func p36NewComplianceSource(t *testing.T, baseURL string, maxPages int) *Source {
	t.Helper()
	s := New()
	s.now = func() time.Time { return time.Date(2026, 7, 15, 10, 0, 0, 0, time.UTC) }
	cfg := sdk.Config{Settings: map[string]string{
		"compliance_access_key": "test-cak-value",
		"base_url":              baseURL,
		"org_ref":               "parent-org-p36",
		"max_pages":             fmt.Sprintf("%d", maxPages),
	}}
	if err := s.Open(context.Background(), cfg); err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

func TestGatherGroupsPaginationAndSCIMBranchesP36(t *testing.T) {
	now := time.Date(2026, 7, 15, 10, 0, 0, 0, time.UTC)

	// Multi-page groups with SCIM active.
	srvSCIM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != groupsPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("page") == "" {
			_, _ = w.Write([]byte(`{"data":[{"id":"g1","name":"eng","source_type":"scim"}],"has_more":true,"next_page":"p2"}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"g2","name":"ops","source_type":"direct"}],"has_more":false}`))
	}))
	defer srvSCIM.Close()

	s := p36NewComplianceSource(t, srvSCIM.URL, 5)
	sink := &p36DirSink{}
	if err := s.gatherGroups(context.Background(), sink, now); err != nil {
		t.Fatalf("gatherGroups SCIM: %v", err)
	}
	if len(sink.findings) != 1 || !strings.Contains(sink.findings[0].Title, "SCIM provisioning ACTIVE: 1 of 2") {
		t.Errorf("unexpected SCIM findings: %+v", sink.findings)
	}

	// Direct-only groups (0 SCIM).
	srvDirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"g1","name":"ops","source_type":"direct"}],"has_more":false}`))
	}))
	defer srvDirect.Close()

	sDirect := p36NewComplianceSource(t, srvDirect.URL, 5)
	sinkDirect := &p36DirSink{}
	if err := sDirect.gatherGroups(context.Background(), sinkDirect, now); err != nil {
		t.Fatalf("gatherGroups direct: %v", err)
	}
	if len(sinkDirect.findings) != 1 || !strings.Contains(sinkDirect.findings[0].Title, "1 total, 0 SCIM-provisioned, 1 direct") {
		t.Errorf("unexpected direct findings: %+v", sinkDirect.findings)
	}

	// Canceled context fails.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.gatherGroups(ctx, &p36DirSink{}, now); err == nil {
		t.Error("expected error for canceled context in gatherGroups")
	}
}

func TestGatherOrgDetailAndPaginationP36(t *testing.T) {
	now := time.Date(2026, 7, 15, 10, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		switch r.URL.Path {
		case "/v1/compliance/organizations/org-1/roles":
			if page == "" {
				_, _ = w.Write([]byte(`{"data":[{"id":"r1","name":"admin"}],"has_more":true,"next_page":"rp2"}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"r2","name":"member"},{"id":"r3","name":"viewer"}],"has_more":false}`))
		case "/v1/compliance/organizations/org-1/users":
			if page == "" {
				_, _ = w.Write([]byte(`{"data":[{"id":"u1"},{"id":"u2"}],"has_more":true,"next_page":"up2"}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"u3"}],"has_more":false}`))
		case "/v1/compliance/organizations/org-2/roles":
			_, _ = w.Write([]byte(`{"data":[{"id":"r1","name":"admin"}],"has_more":false}`))
		case "/v1/compliance/organizations/org-2/users":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"message":"missing user_data scope"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := p36NewComplianceSource(t, srv.URL, 5)
	sink := &p36DirSink{}

	if err := s.gatherOrgDetail(context.Background(), sink, complianceOrg{UUID: "org-1", Name: "One"}, now); err != nil {
		t.Fatalf("gatherOrgDetail org-1: %v", err)
	}
	if len(sink.findings) != 1 || !strings.Contains(sink.findings[0].Title, "3 role(s), 3 user(s)") {
		t.Errorf("unexpected org-1 finding: %+v", sink.findings)
	}

	// Best-effort degradation when users endpoint returns 403.
	if err := s.gatherOrgDetail(context.Background(), sink, complianceOrg{UUID: "org-2", Name: "Two"}, now); err != nil {
		t.Fatalf("gatherOrgDetail org-2: %v", err)
	}
	if len(sink.findings) != 2 || !strings.Contains(sink.findings[1].Title, "user count unavailable") {
		t.Errorf("unexpected org-2 finding: %+v", sink.findings)
	}
}

func TestGatherContentInventoryBranchesP36(t *testing.T) {
	now := time.Date(2026, 7, 15, 10, 0, 0, 0, time.UTC)

	// Active + soft-deleted projects.
	srvOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"p1","created_at":"2026-06-01T00:00:00Z"},{"id":"p2","created_at":"2026-06-01T00:00:00Z","deleted_at":"2026-06-15T00:00:00Z"}],"has_more":false}`))
	}))
	defer srvOK.Close()

	sOK := p36NewComplianceSource(t, srvOK.URL, 5)
	sinkOK := &p36DirSink{}
	if err := sOK.gatherContentInventory(context.Background(), sinkOK, now); err != nil {
		t.Fatalf("gatherContentInventory ok: %v", err)
	}
	if len(sinkOK.findings) != 1 || !strings.Contains(sinkOK.findings[0].Title, "2 project(s) enumerated (1 active, 1 soft-deleted)") {
		t.Errorf("unexpected content inventory finding: %+v", sinkOK.findings)
	}

	// 403 missing scope degrades to honest note.
	srv403 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"message":"forbidden"}}`))
	}))
	defer srv403.Close()

	s403 := p36NewComplianceSource(t, srv403.URL, 5)
	sink403 := &p36DirSink{}
	if err := s403.gatherContentInventory(context.Background(), sink403, now); err != nil {
		t.Fatalf("gatherContentInventory 403 should degrade cleanly: %v", err)
	}
	if len(sink403.findings) != 1 || !strings.Contains(sink403.findings[0].Title, "missing read:compliance_user_data") {
		t.Errorf("unexpected 403 content inventory finding: %+v", sink403.findings)
	}

	// 500 error propagates.
	srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv500.Close()

	s500 := p36NewComplianceSource(t, srv500.URL, 5)
	if err := s500.gatherContentInventory(context.Background(), &p36DirSink{}, now); err == nil {
		t.Error("expected 500 error to propagate from gatherContentInventory")
	}
}

func TestGatherDirectoryTruncationP36(t *testing.T) {
	// Build 102 orgs (2 above defaultMaxOrgs=100), including one empty UUID to verify skip.
	orgs := make([]complianceOrg, 0, defaultMaxOrgs+2)
	orgs = append(orgs, complianceOrg{UUID: "", Name: "Blank"})
	for i := 1; i < defaultMaxOrgs+2; i++ {
		orgs = append(orgs, complianceOrg{UUID: fmt.Sprintf("org-%03d", i), Name: fmt.Sprintf("Org %d", i)})
	}
	orgsBody, err := json.Marshal(organizationsResponse{Data: orgs})
	if err != nil {
		t.Fatalf("marshal orgs: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case p == orgsPath:
			_, _ = w.Write(orgsBody)
		case p == groupsPath:
			_, _ = w.Write([]byte(`{"data":[],"has_more":false}`))
		case strings.HasSuffix(p, "/roles"):
			_, _ = w.Write([]byte(`{"data":[],"has_more":false}`))
		case strings.HasSuffix(p, "/users"):
			_, _ = w.Write([]byte(`{"data":[],"has_more":false}`))
		case strings.HasSuffix(p, "/settings"):
			w.WriteHeader(http.StatusNotFound)
		default:
			_, _ = w.Write([]byte(`{"data":[],"has_more":false}`))
		}
	}))
	defer srv.Close()

	s := p36NewComplianceSource(t, srv.URL, 5)
	sink := &p36DirSink{}
	if err := s.gatherDirectory(context.Background(), sink); err != nil {
		t.Fatalf("gatherDirectory truncation: %v", err)
	}

	var sawTruncated bool
	for _, f := range sink.findings {
		if strings.Contains(f.Title, "truncated at 100 of 102 orgs") {
			sawTruncated = true
			break
		}
	}
	if !sawTruncated {
		t.Errorf("expected truncation finding in %d findings", len(sink.findings))
	}
}
