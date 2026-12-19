// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitlab

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRefPathOKAndIsObjectIDP42(t *testing.T) {
	t.Parallel()

	refCases := []struct {
		ref  string
		want bool
	}{
		{"main", true},
		{"refs/heads/feature/sub-1.0", true},
		{"v1.2.3", true},
		{"", false},
		{"/", false},
		{"/leading", false},
		{"trailing/", false},
		{"a//b", false},
		{".", false},
		{"..", false},
		{"refs/./main", false},
		{"refs/../main", false},
	}
	for _, tc := range refCases {
		if got := refPathOK(tc.ref); got != tc.want {
			t.Errorf("refPathOK(%q) = %v, want %v", tc.ref, got, tc.want)
		}
	}

	oidCases := []struct {
		s    string
		want bool
	}{
		{"0123456789abcdef0123456789abcdef01234567", true},
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", true},
		{"0123456789abcdef0123456789abcdef0123456", false},   // 39 chars
		{"0123456789abcdef0123456789abcdef012345678", false}, // 41 chars
		{"0123456789ABCDEF0123456789abcdef01234567", false},  // uppercase hex
		{"0123456789abcdef0123456789abcdef0123456g", false},  // non-hex char
		{"", false},
	}
	for _, tc := range oidCases {
		if got := isObjectID(tc.s); got != tc.want {
			t.Errorf("isObjectID(%q) = %v, want %v", tc.s, got, tc.want)
		}
	}
}

func TestGitLabConclusionMappingP42(t *testing.T) {
	t.Parallel()

	cases := []struct {
		status string
		want   string
	}{
		{"success", "success"},
		{"failed", "failed"},
		{"canceled", "canceled"},
		{"skipped", "skipped"},
		{"running", ""},
		{"pending", ""},
		{"created", ""},
		{"manual", ""},
		{"", ""},
		{"SUCCESS", ""},
	}
	for _, tc := range cases {
		if got := gitlabConclusion(tc.status); got != tc.want {
			t.Errorf("gitlabConclusion(%q) = %q, want %q", tc.status, got, tc.want)
		}
	}
}

func TestParseGitLabEvidenceEdgeCasesP42(t *testing.T) {
	t.Parallel()

	// Malformed JSON returns an error for both Pipeline Hook and Job Hook.
	if _, ok, err := parseGitLabEvidence("Pipeline Hook", []byte(`{bad`)); err == nil || ok {
		t.Fatalf("Pipeline Hook bad json: ok=%v err=%v, want error", ok, err)
	}
	if _, ok, err := parseGitLabEvidence("Job Hook", []byte(`{bad`)); err == nil || ok {
		t.Fatalf("Job Hook bad json: ok=%v err=%v, want error", ok, err)
	}

	// Missing required fields return (zero, false, nil).
	incomplete := []struct {
		event string
		body  string
	}{
		{"Pipeline Hook", `{"object_attributes":{"sha":"abc","status":"success"},"project":{"path_with_namespace":""}}`},
		{"Pipeline Hook", `{"object_attributes":{"sha":"","status":"success"},"project":{"path_with_namespace":"grp/repo"}}`},
		{"Pipeline Hook", `{"object_attributes":{"sha":"abc","status":""},"project":{"path_with_namespace":"grp/repo"}}`},
		{"Job Hook", `{"sha":"abc","build_name":"lint","build_status":"failed","project":{"path_with_namespace":""}}`},
		{"Job Hook", `{"sha":"","build_name":"lint","build_status":"failed","project":{"path_with_namespace":"grp/repo"}}`},
		{"Job Hook", `{"sha":"abc","build_name":"","build_status":"failed","project":{"path_with_namespace":"grp/repo"}}`},
		{"Job Hook", `{"sha":"abc","build_name":"lint","build_status":"","project":{"path_with_namespace":"grp/repo"}}`},
		{"Note Hook", `{"object_kind":"note"}`},
	}
	for _, tc := range incomplete {
		_, ok, err := parseGitLabEvidence(tc.event, []byte(tc.body))
		if err != nil || ok {
			t.Errorf("parseGitLabEvidence(%q, %s) = (ok=%v, err=%v), want (false, nil)", tc.event, tc.body, ok, err)
		}
	}

	// Job Hook with terminal status populates conclusion.
	sample, ok, err := parseGitLabEvidence("Job Hook", []byte(`{"sha":"deadbeef","build_name":"unit","build_status":"failed","project":{"path_with_namespace":"org/app"}}`))
	if err != nil || !ok {
		t.Fatalf("Job Hook failed status: ok=%v err=%v", ok, err)
	}
	if sample.Name != evidenceMetricName || sample.SubjectKind != "git.repository" || sample.SubjectRef != "org/app" {
		t.Errorf("unexpected sample identity: %+v", sample)
	}
	if sample.Dimensions["conclusion"] != "failed" || sample.Dimensions["event"] != "job" || sample.Dimensions["name"] != "unit" {
		t.Errorf("unexpected dimensions: %+v", sample.Dimensions)
	}
}

func TestAPIGetPaginationAndErrorsP42(t *testing.T) {
	t.Parallel()

	var gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("PRIVATE-TOKEN")
		switch r.URL.Path {
		case "/api/v4/groups/my%2Fgroup/projects", "/api/v4/groups/my/group/projects":
			switch r.URL.Query().Get("page") {
			case "1":
				w.Header().Set("X-Next-Page", "2")
				_, _ = w.Write([]byte(`[{"id":1,"path_with_namespace":"my/group/a"}]`))
			case "2":
				w.Header().Set("X-Next-Page", "not-a-number")
				_, _ = w.Write([]byte(`[{"id":2,"path_with_namespace":"my/group/b"}]`))
			default:
				http.Error(w, "unexpected page", http.StatusBadRequest)
			}
		case "/api/v4/projects/7/repository/branches":
			_, _ = w.Write([]byte(`[{"name":"main"},{"name":"release"}]`))
		case "/api/v4/projects/7/members/all":
			_, _ = w.Write([]byte(`[{"username":"alice","access_level":40}]`))
		case "/api/v4/groups/my%2Fgroup/members/all", "/api/v4/groups/my/group/members/all":
			_, _ = w.Write([]byte(`[{"username":"bob","access_level":50}]`))
		case "/status-500":
			http.Error(w, "boom", http.StatusInternalServerError)
		case "/bad-json":
			_, _ = w.Write([]byte(`not-json`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src := &Source{
		apiBase: srv.URL,
		group:   "my/group",
		token:   "glpat-" + "p42-test",
		client:  srv.Client(),
	}

	projects, err := src.listProjects(context.Background())
	if err != nil {
		t.Fatalf("listProjects: %v", err)
	}
	if len(projects) != 2 || projects[0].ID != 1 || projects[1].ID != 2 {
		t.Fatalf("projects = %+v, want 2 paginated items", projects)
	}
	if gotToken != "glpat-"+"p42-test" {
		t.Errorf("PRIVATE-TOKEN = %q, want glpat-"+"p42-test", gotToken)
	}

	branches, err := src.listBranches(context.Background(), 7)
	if err != nil || len(branches) != 2 || branches[0] != "main" || branches[1] != "release" {
		t.Fatalf("listBranches = (%v, %v)", branches, err)
	}

	pm, err := src.listProjectMembers(context.Background(), 7)
	if err != nil || len(pm) != 1 || pm[0].Username != "alice" || pm[0].AccessLevel != accessMaintainer {
		t.Fatalf("listProjectMembers = (%+v, %v)", pm, err)
	}

	gm, err := src.listGroupMembers(context.Background())
	if err != nil || len(gm) != 1 || gm[0].Username != "bob" || gm[0].AccessLevel != accessOwner {
		t.Fatalf("listGroupMembers = (%+v, %v)", gm, err)
	}

	var dst []apiProject
	if _, err := src.apiGet(context.Background(), srv.URL+"/status-500", &dst); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("status-500 err = %v, want HTTP 500", err)
	}
	if _, err := src.apiGet(context.Background(), srv.URL+"/bad-json", &dst); err == nil || !strings.Contains(err.Error(), "decode:") {
		t.Errorf("bad-json err = %v, want decode error", err)
	}
}
