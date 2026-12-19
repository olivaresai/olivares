// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package github

import (
	"strings"
	"testing"
)

func TestRefPathOKP52(t *testing.T) {
	cases := []struct {
		ref  string
		want bool
	}{
		{"main", true},
		{"refs/heads/release/1.0", true},
		{"feature_branch-1", true},
		{"", false},
		{"/main", false},
		{"main/", false},
		{"refs//heads", false},
		{".", false},
		{"..", false},
		{"refs/./main", false},
		{"refs/../main", false},
	}
	for _, tc := range cases {
		if got := refPathOK(tc.ref); got != tc.want {
			t.Errorf("refPathOK(%q) = %v, want %v", tc.ref, got, tc.want)
		}
	}
}

func TestIsObjectIDP52(t *testing.T) {
	validSHA := strings.Repeat("a1b2c3d4", 5)
	cases := []struct {
		in   string
		want bool
	}{
		{validSHA, true},
		{strings.Repeat("0", 40), true},
		{strings.Repeat("f", 40), true},
		{strings.Repeat("a", 39), false},
		{strings.Repeat("a", 41), false},
		{strings.ToUpper(validSHA), false},
		{strings.Repeat("g", 40), false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isObjectID(tc.in); got != tc.want {
			t.Errorf("isObjectID(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestParseCSVSetAndBindPolicyP52(t *testing.T) {
	got := parseCSVSet(" Claude, copilot , ,CURSOR,claude ")
	if len(got) != 3 {
		t.Fatalf("parseCSVSet len = %d, want 3 (%v)", len(got), got)
	}
	for _, k := range []string{"claude", "copilot", "cursor"} {
		if _, ok := got[k]; !ok {
			t.Errorf("parseCSVSet missing %q", k)
		}
	}
	if empty := parseCSVSet(" , , "); len(empty) != 0 {
		t.Fatalf("parseCSVSet(empty) len = %d, want 0", len(empty))
	}

	s := &Source{allowPublicBind: false}
	p := s.bindPolicy()
	if p.Component != "github" || p.AllowPublic || p.OptIn != cfgAllowPublicBind {
		t.Fatalf("unexpected default bindPolicy: %+v", p)
	}
	s.allowPublicBind = true
	if !s.bindPolicy().AllowPublic {
		t.Fatalf("bindPolicy().AllowPublic = false, want true")
	}
}

func TestParseGitHubEvidenceAndSampleP52(t *testing.T) {
	if _, _, err := parseGitHubEvidence("check_run", []byte("{not-json")); err == nil {
		t.Fatalf("parseGitHubEvidence(invalid json) succeeded, want error")
	}

	checkRunBody := []byte(`{
		"repository": {"full_name": "acme/widgets"},
		"check_run": {"name": "unit-tests", "status": "completed", "conclusion": "success", "head_sha": "0123456789abcdef0123456789abcdef01234567"}
	}`)
	sample, ok, err := parseGitHubEvidence("check_run", checkRunBody)
	if err != nil || !ok {
		t.Fatalf("parseGitHubEvidence(check_run) = ok:%v err:%v, want ok:true err:nil", ok, err)
	}
	if sample.Name != evidenceMetricName || sample.SubjectRef != "acme/widgets" || sample.Dimensions["name"] != "unit-tests" || sample.Dimensions["conclusion"] != "success" {
		t.Fatalf("unexpected check_run sample: %+v", sample)
	}

	suiteDefaultName := []byte(`{
		"repository": {"full_name": "acme/widgets"},
		"check_suite": {"status": "completed", "conclusion": "failure", "head_sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	}`)
	sample, ok, err = parseGitHubEvidence("check_suite", suiteDefaultName)
	if err != nil || !ok {
		t.Fatalf("parseGitHubEvidence(check_suite) = ok:%v err:%v", ok, err)
	}
	if sample.Dimensions["name"] != "check_suite" || sample.Dimensions["event"] != "check_suite" {
		t.Fatalf("unexpected check_suite default name: %+v", sample.Dimensions)
	}

	workflowBody := []byte(`{
		"repository": {"full_name": "acme/widgets"},
		"workflow_run": {"name": "CI", "status": "in_progress", "conclusion": "", "head_sha": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	}`)
	sample, ok, err = parseGitHubEvidence("workflow_run", workflowBody)
	if err != nil || !ok || sample.Dimensions["name"] != "CI" || sample.Dimensions["status"] != "in_progress" {
		t.Fatalf("unexpected workflow_run sample: ok=%v err=%v sample=%+v", ok, err, sample)
	}

	// Unknown event, nil sub-struct, and missing required fields are accepted and ignored (ok=false, err=nil).
	ignored := []struct {
		event string
		body  string
	}{
		{"push", `{"repository":{"full_name":"acme/widgets"}}`},
		{"check_run", `{"repository":{"full_name":"acme/widgets"}}`},
		{"check_suite", `{"repository":{"full_name":"acme/widgets"}}`},
		{"workflow_run", `{"repository":{"full_name":"acme/widgets"}}`},
		{"check_run", `{"repository":{"full_name":""},"check_run":{"name":"ci","status":"completed","head_sha":"abc"}}`},
		{"check_run", `{"repository":{"full_name":"acme/widgets"},"check_run":{"name":"ci","status":"","head_sha":"abc"}}`},
	}
	for _, tc := range ignored {
		if _, ok, err := parseGitHubEvidence(tc.event, []byte(tc.body)); err != nil || ok {
			t.Errorf("parseGitHubEvidence(%q) = ok:%v err:%v, want ok:false err:nil", tc.event, ok, err)
		}
	}

	direct := evidenceSample("acme/repo", "deadbeef", "lint", "completed", "success", "check_run")
	if direct.Value != 1 || direct.Unit != "1" || direct.SubjectKind != "git.repository" || direct.Dimensions["head_sha"] != "deadbeef" {
		t.Fatalf("unexpected evidenceSample: %+v", direct)
	}
}
