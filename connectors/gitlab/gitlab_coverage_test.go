// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitlab

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk/model"
)

func covGitLabSign(id, ts string, body, key []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "."))
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func TestCovGitLabAccessLevelToModeAndBuildACLEdge(t *testing.T) {
	cases := []struct {
		level int
		want  model.AccessMode
	}{
		{level: accessOwner, want: model.ModeReadWrite},
		{level: accessMaintainer, want: model.ModeReadWrite},
		{level: accessDeveloper, want: model.ModeWrite},
		{level: accessReporter, want: model.ModeRead},
		{level: accessGuest, want: model.ModeRead},
		{level: 0, want: model.ModeRead},
	}
	for _, tc := range cases {
		if got := accessLevelToMode(tc.level); got != tc.want {
			t.Fatalf("accessLevelToMode(%d) = %q, want %q", tc.level, got, tc.want)
		}
	}

	edge := buildACLEdge("alice", "mygroup/service", accessMaintainer)
	if edge.OriginKind != identity.OriginKind || edge.OriginRef != "user:alice" {
		t.Fatalf("origin = (%q, %q), want (%q, user:alice)", edge.OriginKind, edge.OriginRef, identity.OriginKind)
	}
	if edge.ResourceKind != "gitlab.project" || edge.ResourceRef != "mygroup/service" || edge.Mode != model.ModeReadWrite || edge.Source != model.SignalPolicy {
		t.Fatalf("unexpected ACL edge: %+v", edge)
	}
}

func TestCovGitLabBranchFromRefAndParseCoAuthors(t *testing.T) {
	if got := branchFromRef("refs/heads/main"); got != "main" {
		t.Fatalf("branchFromRef(head) = %q, want main", got)
	}
	if got := branchFromRef("refs/tags/v2.0"); got != "v2.0" {
		t.Fatalf("branchFromRef(tag) = %q, want v2.0", got)
	}
	if got := branchFromRef("custom-ref"); got != "custom-ref" {
		t.Fatalf("branchFromRef(plain) = %q, want custom-ref", got)
	}

	msg := "chore: update\nCo-Authored-By: Copilot <copilot@example.com>\nco-authored-by: Claude AI <claude@example.com>\nCo-Authored-By:   "
	got := parseCoAuthors(msg)
	if len(got) != 2 || got[0] != "Copilot" || got[1] != "Claude" {
		t.Fatalf("parseCoAuthors() = %v, want [Copilot Claude]", got)
	}
}

func TestCovGitLabBuildPushMREdgesAndPollEdge(t *testing.T) {
	s := &Source{
		agentMarkers: map[string]struct{}{"claude": {}},
		botAccounts:  map[string]struct{}{"ci-bot": {}},
	}

	// Push with agent marker + human pusher emits both agent (approximate) and human (attributed).
	edges := s.buildPushEdges(pushHook{
		Ref:       "refs/heads/main",
		Project:   projectRef{PathWithNamespace: "mygroup/app"},
		UserLogin: "alice",
		Commits:   []commitRef{{Message: "feat\n\nCo-Authored-By: Claude <noreply@example.com>"}},
	})
	if len(edges) != 2 {
		t.Fatalf("marker+human push edges = %d, want 2: %+v", len(edges), edges)
	}
	if edges[0].OriginKind != "agent" || edges[0].OriginRef != "claude" || edges[0].Confidence != model.ConfidenceApproximate {
		t.Fatalf("first edge = %+v", edges[0])
	}
	if edges[1].OriginKind != identity.OriginKind || edges[1].OriginRef != "alice" || edges[1].Confidence != model.ConfidenceAttributed {
		t.Fatalf("second edge = %+v", edges[1])
	}

	// Bot pusher emits attributed agent edge and does not emit human fallback.
	botEdges := s.buildPushEdges(pushHook{
		Ref:       "refs/heads/release",
		Project:   projectRef{PathWithNamespace: "mygroup/app"},
		UserLogin: "ci-bot",
	})
	if len(botEdges) != 1 || botEdges[0].OriginKind != "agent" || botEdges[0].OriginRef != "ci-bot" || botEdges[0].Confidence != model.ConfidenceAttributed {
		t.Fatalf("bot push edges = %+v", botEdges)
	}

	// MR actions: unknown returns nil; open/merge -> ModeWrite; close/update -> ModeRead; SourceBranch fallback.
	if got := s.buildMREdges(mergeRequestHook{ObjectAttributes: mrAttributes{Action: "approved"}}); len(got) != 0 {
		t.Fatalf("ignored MR action edges = %d, want 0", len(got))
	}
	mrOpen := s.buildMREdges(mergeRequestHook{
		ObjectAttributes: mrAttributes{Action: "open", SourceBranch: "feat-1"},
		Project:          projectRef{PathWithNamespace: "mygroup/app"},
		User:             glUserRef{Username: "ci-bot"},
	})
	if len(mrOpen) != 1 || mrOpen[0].Mode != model.ModeWrite || mrOpen[0].OriginKind != "agent" || mrOpen[0].Labels["branch"] != "feat-1" {
		t.Fatalf("MR open edge = %+v", mrOpen)
	}
	mrUpdate := s.buildMREdges(mergeRequestHook{
		ObjectAttributes: mrAttributes{Action: "update", TargetBranch: "main", SourceBranch: "feat-1"},
		Project:          projectRef{PathWithNamespace: "mygroup/app"},
		User:             glUserRef{Username: "alice"},
	})
	if len(mrUpdate) != 1 || mrUpdate[0].Mode != model.ModeRead || mrUpdate[0].Labels["branch"] != "main" {
		t.Fatalf("MR update edge = %+v", mrUpdate)
	}

	poll := buildPollEdge("mygroup/app", "main")
	if poll.OriginRef != "poll" || poll.Mode != model.ModeRead || poll.Confidence != model.ConfidenceApproximate || poll.Labels["branch"] != "main" {
		t.Fatalf("poll edge = %+v", poll)
	}
}

func TestCovGitLabVerifyTokenAndSigned(t *testing.T) {
	if !verifyToken("secret-1", "secret-1") {
		t.Fatal("verifyToken rejected matching token")
	}
	if verifyToken("secret-1", "secret-2") {
		t.Fatal("verifyToken accepted mismatched token")
	}

	key := []byte("signing-key-bytes")
	body := []byte(`{"ref":"refs/heads/main"}`)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ts := strconv.FormatInt(now.Unix(), 10)
	sig := covGitLabSign("msg-1", ts, body, key)

	// Valid signature (alongside an older rotated signature).
	h := http.Header{}
	h.Set("webhook-id", "msg-1")
	h.Set("webhook-timestamp", ts)
	h.Set("webhook-signature", "v1,other "+sig)
	if !verifySigned(h, body, key, now) {
		t.Fatal("verifySigned rejected valid signature")
	}

	// Expired timestamp (> 5m).
	if verifySigned(h, body, key, now.Add(6*time.Minute)) {
		t.Fatal("verifySigned accepted expired timestamp")
	}
	// Future timestamp beyond tolerance.
	if verifySigned(h, body, key, now.Add(-6*time.Minute)) {
		t.Fatal("verifySigned accepted far-future timestamp")
	}
	// Missing webhook-id.
	hNoID := h.Clone()
	hNoID.Del("webhook-id")
	if verifySigned(hNoID, body, key, now) {
		t.Fatal("verifySigned accepted missing webhook-id")
	}
	// Non-numeric timestamp.
	hBadTS := h.Clone()
	hBadTS.Set("webhook-timestamp", "not-a-number")
	if verifySigned(hBadTS, body, key, now) {
		t.Fatal("verifySigned accepted non-numeric timestamp")
	}
	// Wrong key.
	if verifySigned(h, body, []byte("wrong-key"), now) {
		t.Fatal("verifySigned accepted wrong signing key")
	}
}

func TestCovGitLabHandleWebhookAndSyncACL(t *testing.T) {
	s := &Source{webhookSecret: "tok-secret"}
	sink := &collectSink{}
	handler := s.handleWebhook(sink)

	// Method not allowed.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/hook", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", rec.Code)
	}

	// Wrong token -> 403.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/hook", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("X-Gitlab-Token", "wrong")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bad token status = %d, want 403", rec.Code)
	}

	// Malformed Push Hook JSON -> 400.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/hook", bytes.NewReader([]byte(`{bad`)))
	req.Header.Set("X-Gitlab-Token", "tok-secret")
	req.Header.Set("X-Gitlab-Event", "Push Hook")
	req.Header.Set("Idempotency-Key", "k-bad")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad push JSON status = %d, want 400", rec.Code)
	}

	// Valid Push Hook emits once; duplicate Idempotency-Key dropped.
	pushBody := []byte(`{"ref":"refs/heads/main","project":{"path_with_namespace":"mygroup/app"},"user_username":"alice"}`)
	for i := 0; i < 2; i++ {
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/hook", bytes.NewReader(pushBody))
		req.Header.Set("X-Gitlab-Token", "tok-secret")
		req.Header.Set("X-Gitlab-Event", "Push Hook")
		req.Header.Set("Idempotency-Key", "k-push-1")
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("push attempt %d status = %d, want 200", i, rec.Code)
		}
	}
	if len(sink.edges()) != 1 {
		t.Fatalf("emitted edges = %d, want 1", len(sink.edges()))
	}

	// syncACL against httptest server.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v4/groups/mygroup/projects":
			_, _ = w.Write([]byte(`[{"id":42,"path_with_namespace":"mygroup/app","default_branch":"main"}]`))
		case "/api/v4/projects/42/members/all":
			_, _ = w.Write([]byte(`[{"username":"bob","access_level":30}]`))
		case "/api/v4/groups/mygroup/members/all":
			_, _ = w.Write([]byte(`[{"username":"carol","access_level":50}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	aclSrc := &Source{
		group:   "mygroup",
		apiBase: srv.URL,
		token:   "test-token",
		client:  srv.Client(),
	}
	aclSink := &collectSink{}
	if err := aclSrc.syncACL(context.Background(), aclSink); err != nil {
		t.Fatalf("syncACL() error: %v", err)
	}
	aclEdges := aclSink.edges()
	if len(aclEdges) != 2 {
		t.Fatalf("syncACL emitted %d edges, want 2: %+v", len(aclEdges), aclEdges)
	}
	if aclEdges[0].OriginRef != "user:bob" || aclEdges[0].Mode != model.ModeWrite {
		t.Fatalf("project member edge = %+v", aclEdges[0])
	}
	if aclEdges[1].OriginRef != "user:carol" || aclEdges[1].Mode != model.ModeReadWrite {
		t.Fatalf("group member edge = %+v", aclEdges[1])
	}
}
