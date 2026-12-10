// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// effectiveRightsFixture is an answer of GET /v1/auth/effective-rights: an agent reached
// through an agent group of another workspace, with grant, filter and forbid explanations,
// fresh directory membership data, and one right the engine could not decide.
func effectiveRightsFixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../web/src/features/console/testdata/effective-rights.json")
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		t.Fatal(err)
	}
	return compact.String()
}

// rightsServer answers the effective-rights read with body and status, recording each request.
func rightsServer(t *testing.T, status int, body string) (*httptest.Server, *[]*http.Request) {
	t.Helper()
	var seen []*http.Request
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server, &seen
}

func rightsArgs(server string, extra ...string) []string {
	return append([]string{"governance", "rbac", "rights", "agent", "a-1",
		"--server", server, "--token", "olvs_admin-fixture", "--tenant", "tenant-a", "--insecure"}, extra...)
}

func TestGovernanceRBACRightsReadsTheEngineAnswer(t *testing.T) {
	server, seen := rightsServer(t, http.StatusOK, effectiveRightsFixture(t))

	out, stderr, err := execRoot(t, rightsArgs(server.URL, "--subject", "u-1")...)
	if err != nil {
		t.Fatalf("rights: %v %s", err, stderr)
	}
	if len(*seen) != 1 {
		t.Fatalf("requests = %d, want 1", len(*seen))
	}
	r := (*seen)[0]
	q := r.URL.Query()
	if r.Method != http.MethodGet || r.URL.Path != "/v1/auth/effective-rights" ||
		q.Get("subject_type") != "user" || q.Get("subject_id") != "u-1" || q.Get("kind") != "agent" || q.Get("id") != "a-1" {
		t.Fatalf("request = %s %s", r.Method, r.URL)
	}
	if r.Header.Get("Authorization") != "Bearer olvs_admin-fixture" || r.Header.Get("X-Olivares-Tenant") != "tenant-a" {
		t.Fatal("request did not carry the caller's credential and tenant")
	}
	for _, want := range []string{
		"workspace payments > agent_group ops (workspace default) > agent a-1",
		"user u-1", "agent a-1", "not a deny",
		"MEMBERSHIP AS OF  2026-10-27T06:30:00Z",
		"Browse: grant g-1 at workspace payments via user u-1 > group g-1 > group g-2",
		"Supervisor: removed by irf irf-1 at workspace payments",
		"Read: removed by forbid forbid-1 at workspace payments",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	// Each right on its own row with its own state, as the engine paired them.
	for _, row := range []string{`(?m)^Supervisor\s+not held$`, `(?m)^Browse\s+held$`, `(?m)^Write\s+unknown$`} {
		if !regexp.MustCompile(row).MatchString(out) {
			t.Errorf("output lacks row %s:\n%s", row, out)
		}
	}
}

func TestGovernanceRBACRightsRefusesABodyThatIsNotAnAnswer(t *testing.T) {
	for _, body := range []string{`{}`, `{"path":[],"rights":[]}`, `null`} {
		server, _ := rightsServer(t, http.StatusOK, body)

		out, _, err := execRoot(t, rightsArgs(server.URL, "--subject", "u-1")...)
		if err == nil || exitcode.From(err) != exitcode.Server {
			t.Fatalf("body %s: err = %v (exit %d), want exit %d", body, err, exitcode.From(err), exitcode.Server)
		}
		if strings.Contains(out, "right") {
			t.Fatalf("body %s printed an answer:\n%s", body, out)
		}
	}
}

func TestGovernanceRBACRightsAsksForATokenSubject(t *testing.T) {
	server, seen := rightsServer(t, http.StatusOK, effectiveRightsFixture(t))

	if _, stderr, err := execRoot(t, rightsArgs(server.URL, "--subject", "t-9", "--subject-type", "token")...); err != nil {
		t.Fatalf("rights: %v %s", err, stderr)
	}
	if q := (*seen)[0].URL.Query(); q.Get("subject_type") != "token" || q.Get("subject_id") != "t-9" {
		t.Fatalf("query = %s", (*seen)[0].URL.RawQuery)
	}
}

func TestGovernanceRBACRightsJSONIsTheEngineAnswer(t *testing.T) {
	server, _ := rightsServer(t, http.StatusOK, effectiveRightsFixture(t))

	out, stderr, err := execRoot(t, rightsArgs(server.URL, "--subject", "u-1", "-o", "json")...)
	if err != nil {
		t.Fatalf("rights: %v %s", err, stderr)
	}
	var got, want any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	_ = json.Unmarshal([]byte(effectiveRightsFixture(t)), &want)
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("json = %s, want %s", gotJSON, wantJSON)
	}
}

// The previous response had no explanation fields. It remains a valid answer, with no
// fabricated grant or membership line.
func TestGovernanceRBACRightsAcceptsThePreviousResponse(t *testing.T) {
	previous := `{"subject":{"kind":"user","id":"u-1"},"node":{"kind":"agent","id":"a-1"},"assurance":3,` +
		`"path":[{"kind":"agent","ref":"a-1"}],"rights":[{"name":"Read","state":"held"}]}`
	server, _ := rightsServer(t, http.StatusOK, previous)

	out, stderr, err := execRoot(t, rightsArgs(server.URL, "--subject", "u-1")...)
	if err != nil {
		t.Fatalf("previous response: %v %s", err, stderr)
	}
	for _, unwanted := range []string{"MEMBERSHIP AS OF", ": grant ", ": removed by "} {
		if strings.Contains(out, unwanted) {
			t.Errorf("previous response gained %q:\n%s", unwanted, out)
		}
	}
}

func TestGovernanceRBACRightsNoUnknownNoteWhenEveryRightWasDecided(t *testing.T) {
	decided := strings.Replace(effectiveRightsFixture(t), `"unknown"`, `"not_held"`, 1)
	server, _ := rightsServer(t, http.StatusOK, decided)

	out, stderr, err := execRoot(t, rightsArgs(server.URL, "--subject", "u-1")...)
	if err != nil {
		t.Fatalf("rights: %v %s", err, stderr)
	}
	if strings.Contains(out, "not a deny") {
		t.Fatalf("unknown note printed with no unknown right:\n%s", out)
	}
}

func TestGovernanceRBACRightsRequiresASubject(t *testing.T) {
	server, seen := rightsServer(t, http.StatusOK, effectiveRightsFixture(t))

	_, _, err := execRoot(t, rightsArgs(server.URL)...)
	if err == nil || !strings.Contains(err.Error(), "subject") {
		t.Fatalf("err = %v, want the missing --subject refused", err)
	}
	if len(*seen) != 0 {
		t.Fatal("a request was sent without a subject")
	}
}

func TestGovernanceRBACRightsKeepsTheEngineRefusal(t *testing.T) {
	server, _ := rightsServer(t, http.StatusNotFound, `{"error":"not found"}`)

	out, _, err := execRoot(t, rightsArgs(server.URL, "--subject", "u-1")...)
	if err == nil || exitcode.From(err) != exitcode.NotFound {
		t.Fatalf("err = %v (exit %d), want exit %d", err, exitcode.From(err), exitcode.NotFound)
	}
	if strings.Contains(out, "right") {
		t.Fatalf("a refusal printed rights:\n%s", out)
	}
}

func TestGovernanceRBACRightsStripsControlCharactersFromTheAnswer(t *testing.T) {
	hostile := strings.Replace(effectiveRightsFixture(t), `"ref":"payments"`, `"ref":"pay\u001b[2Jments"`, 1)
	server, _ := rightsServer(t, http.StatusOK, hostile)

	out, stderr, err := execRoot(t, rightsArgs(server.URL, "--subject", "u-1")...)
	if err != nil {
		t.Fatalf("rights: %v %s", err, stderr)
	}
	if strings.ContainsRune(out, '\x1b') {
		t.Fatalf("terminal escape reached the output: %q", out)
	}
}

func TestGovernanceRBACGrantsAddAndRemove(t *testing.T) {
	const (
		deptID      = "0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b13"
		groupID     = "0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b14"
		userID      = "0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b15"
		folderResID = "0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b20"
		grantID     = "0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b30"
	)
	var created []map[string]any
	var deleted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/m/sessions/workspaces":
			_, _ = w.Write([]byte(`{"items":[{"workspace_ref":"ws-1","resource_id":"` + folderResID + `","name":"Finance reports","state":"active"}],"has_more":false}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/m/governance/rbac/grants":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			created = append(created, body)
			body["id"] = grantID
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(body)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/m/governance/rbac/grants/"+grantID:
			deleted = append(deleted, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	base := []string{"--server", srv.URL, "--token", "stub-token", "--tenant", "tenant-a"}

	// Department folder grant resolved by folder name
	out, stderr, err := execRoot(t, append([]string{"governance", "rbac", "grants", "add", "--department", deptID, "--folder", "Finance reports", "--role", "editor"}, base...)...)
	if err != nil {
		t.Fatalf("grants add --department --folder: %v stderr=%q", err, stderr)
	}
	if !strings.Contains(out, grantID) {
		t.Errorf("grants add text output = %q, want grant id %s", out, grantID)
	}
	if len(created) != 1 || created[0]["subject_kind"] != "department" || created[0]["subject_ref"] != deptID ||
		created[0]["scope_tree"] != "folder" || created[0]["scope_ref"] != folderResID || created[0]["role"] != "editor" {
		t.Fatalf("department grant payload = %+v", created)
	}

	// Group folder grant by folder resource id, JSON output
	out, stderr, err = execRoot(t, append([]string{"governance", "rbac", "grants", "add", "--group", groupID, "--folder", folderResID, "--role", "viewer", "-o", "json"}, base...)...)
	if err != nil {
		t.Fatalf("grants add --group -o json: %v stderr=%q", err, stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil || got["id"] != grantID || got["subject_kind"] != "group" {
		t.Fatalf("grants add JSON = %q (err=%v)", out, err)
	}

	// User folder grant
	_, stderr, err = execRoot(t, append([]string{"governance", "rbac", "grants", "add", "--user", userID, "--folder", folderResID, "--role", "viewer"}, base...)...)
	if err != nil {
		t.Fatalf("grants add --user: %v stderr=%q", err, stderr)
	}
	if len(created) != 3 || created[2]["subject_kind"] != "user" || created[2]["subject_ref"] != userID {
		t.Fatalf("user grant payload = %+v", created[2])
	}

	// Revoke grant
	out, stderr, err = execRoot(t, append([]string{"governance", "rbac", "grants", "rm", grantID}, base...)...)
	if err != nil {
		t.Fatalf("grants rm: %v stderr=%q", err, stderr)
	}
	if len(deleted) != 1 || !strings.Contains(out, grantID) {
		t.Fatalf("grants rm: deleted=%v out=%q", deleted, out)
	}

	// Mutually exclusive subject flags refused with exitcode.Usage
	_, _, err = execRoot(t, append([]string{"governance", "rbac", "grants", "add", "--user", userID, "--department", deptID, "--folder", folderResID, "--role", "viewer"}, base...)...)
	if exitcode.From(err) != exitcode.Usage {
		t.Errorf("multiple subjects: err=%v (exit %d), want exit %d", err, exitcode.From(err), exitcode.Usage)
	}
}
