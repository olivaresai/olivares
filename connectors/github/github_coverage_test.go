// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package github

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestCovGitHubPermissionToMode(t *testing.T) {
	cases := []struct {
		name string
		perm permissionSet
		want model.AccessMode
	}{
		{name: "admin_precedence", perm: permissionSet{Admin: true, Push: true, Pull: true}, want: model.ModeReadWrite},
		{name: "push_precedence", perm: permissionSet{Push: true, Pull: true}, want: model.ModeWrite},
		{name: "pull_only", perm: permissionSet{Pull: true}, want: model.ModeRead},
		{name: "none", perm: permissionSet{}, want: model.ModeUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := permissionToMode(tc.perm); got != tc.want {
				t.Fatalf("permissionToMode(%+v) = %q, want %q", tc.perm, got, tc.want)
			}
		})
	}
}

func TestCovGitHubBranchFromRefAndParseCoAuthors(t *testing.T) {
	if got := branchFromRef("refs/heads/main"); got != "main" {
		t.Fatalf("branchFromRef(main) = %q, want main", got)
	}
	if got := branchFromRef("refs/heads/feat/sub"); got != "feat/sub" {
		t.Fatalf("branchFromRef(feat/sub) = %q, want feat/sub", got)
	}
	if got := branchFromRef("refs/tags/v1.0.0"); got != "" {
		t.Fatalf("branchFromRef(tag) = %q, want empty", got)
	}
	if got := branchFromRef(""); got != "" {
		t.Fatalf("branchFromRef(empty) = %q, want empty", got)
	}

	msg := "feat: add tests\n\nCo-Authored-By: Claude <claude@example.com>\nco-authored-by: HelperBot\nCo-Authored-By:   \nSigned-off-by: Dev <dev@example.com>"
	names := parseCoAuthors(msg)
	if len(names) != 2 || names[0] != "Claude" || names[1] != "HelperBot" {
		t.Fatalf("parseCoAuthors() = %v, want [Claude HelperBot]", names)
	}
}

func TestCovGitHubBuildPushPRAndReconEdges(t *testing.T) {
	s := &Source{
		org:          "acme",
		agentMarkers: map[string]struct{}{"claude": {}},
		botAccounts:  map[string]struct{}{"dependabot[bot]": {}},
	}

	// Non-branch ref (tag) produces no edges.
	if edges := s.buildPushEdges(pushEvent{Ref: "refs/tags/v1"}); len(edges) != 0 {
		t.Fatalf("tag push edges = %d, want 0", len(edges))
	}

	// Human push without agent marker.
	humanEdges := s.buildPushEdges(pushEvent{
		Ref:        "refs/heads/main",
		Repository: repoRef{FullName: "acme/app"},
		Pusher:     userRef{Login: "alice"},
	})
	if len(humanEdges) != 1 || humanEdges[0].OriginKind != identity.OriginKind || humanEdges[0].OriginRef != "alice" || humanEdges[0].Confidence != model.ConfidenceAttributed || humanEdges[0].Labels["branch"] != "main" {
		t.Fatalf("human push edge = %+v", humanEdges)
	}

	// Bot pusher attributed directly to agent.
	botEdges := s.buildPushEdges(pushEvent{
		Ref:        "refs/heads/deps",
		Repository: repoRef{FullName: "acme/app"},
		Pusher:     userRef{Login: "dependabot[bot]"},
	})
	if len(botEdges) != 1 || botEdges[0].OriginKind != "agent" || botEdges[0].OriginRef != "dependabot[bot]" || botEdges[0].Confidence != model.ConfidenceAttributed {
		t.Fatalf("bot push edge = %+v", botEdges)
	}

	// Co-Authored-By marker produces approximate agent attribution.
	markerEdges := s.buildPushEdges(pushEvent{
		Ref:        "refs/heads/feature",
		Repository: repoRef{FullName: "acme/app"},
		Pusher:     userRef{Login: "alice"},
		Commits:    []commitRef{{Message: "fix\n\nCo-Authored-By: Claude <noreply@example.com>"}},
	})
	if len(markerEdges) != 1 || markerEdges[0].OriginKind != "agent" || markerEdges[0].OriginRef != "claude" || markerEdges[0].Confidence != model.ConfidenceApproximate {
		t.Fatalf("marker push edge = %+v", markerEdges)
	}

	// PR opened uses head branch; merged uses base branch; unmerged close and synchronize return nil.
	if edges := s.buildPREdges(pullRequestEvent{Action: "synchronize"}); len(edges) != 0 {
		t.Fatalf("synchronize PR edges = %d, want 0", len(edges))
	}
	if edges := s.buildPREdges(pullRequestEvent{Action: "closed", PullRequest: prRef{Merged: false}}); len(edges) != 0 {
		t.Fatalf("unmerged closed PR edges = %d, want 0", len(edges))
	}
	opened := s.buildPREdges(pullRequestEvent{
		Action:      "opened",
		Repository:  repoRef{FullName: "acme/app"},
		Sender:      userRef{Login: "dependabot[bot]"},
		PullRequest: prRef{Head: branchRef{Ref: "fix-1"}, Base: branchRef{Ref: "main"}},
	})
	if len(opened) != 1 || opened[0].OriginKind != "agent" || opened[0].Labels["branch"] != "fix-1" {
		t.Fatalf("opened PR edge = %+v", opened)
	}
	merged := s.buildPREdges(pullRequestEvent{
		Action:      "closed",
		Repository:  repoRef{FullName: "acme/app"},
		Sender:      userRef{Login: "alice"},
		PullRequest: prRef{Merged: true, Head: branchRef{Ref: "fix-1"}, Base: branchRef{Ref: "main"}},
	})
	if len(merged) != 1 || merged[0].OriginKind != identity.OriginKind || merged[0].Labels["branch"] != "main" {
		t.Fatalf("merged PR edge = %+v", merged)
	}

	// Reconciliation edge.
	recon := s.buildReconEdges("acme/app", "main")
	if len(recon) != 1 || recon[0].OriginRef != "org:acme" || recon[0].Mode != model.ModeRead || recon[0].Confidence != model.ConfidenceApproximate {
		t.Fatalf("recon edge = %+v", recon)
	}
}

func TestCovGitHubVerifySignatureAndWebhook(t *testing.T) {
	payload := []byte(`{"ref":"refs/heads/main","repository":{"full_name":"acme/app"},"pusher":{"login":"alice"}}`)
	secret := "hook-" + "secret-value"
	validSig := signPayload(payload, secret)

	if !verifySignature(payload, validSig, secret) {
		t.Fatal("verifySignature rejected valid signature")
	}
	if verifySignature(payload, "md5=deadbeef", secret) {
		t.Fatal("verifySignature accepted non-sha256 prefix")
	}
	if verifySignature(payload, validSig, "wrong-secret") {
		t.Fatal("verifySignature accepted wrong secret")
	}

	s := &Source{webhookSecret: secret}
	sink := &collectSink{}
	handler := s.handleWebhook(sink)

	// Non-POST rejected with 405.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/webhook", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", rec.Code)
	}

	// Invalid signature rejected with 403.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(payload))
	req.Header.Set("X-Hub-Signature-256", "sha256=invalid")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bad sig status = %d, want 403", rec.Code)
	}

	// Malformed push JSON rejected with 400.
	badBody := []byte(`{not-json`)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(badBody))
	req.Header.Set("X-Hub-Signature-256", signPayload(badBody, secret))
	req.Header.Set("X-GitHub-Event", "push")
	req.Header.Set("X-GitHub-Delivery", "del-bad-json")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad push JSON status = %d, want 400", rec.Code)
	}

	// Unhandled event accepted with 200 and emits nothing.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(payload))
	req.Header.Set("X-Hub-Signature-256", validSig)
	req.Header.Set("X-GitHub-Event", "ping")
	req.Header.Set("X-GitHub-Delivery", "del-ping")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ping status = %d, want 200", rec.Code)
	}

	// Valid push emits once; duplicate delivery ID is dropped.
	for i := 0; i < 2; i++ {
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(payload))
		req.Header.Set("X-Hub-Signature-256", validSig)
		req.Header.Set("X-GitHub-Event", "push")
		req.Header.Set("X-GitHub-Delivery", "del-push-1")
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("push attempt %d status = %d, want 200", i, rec.Code)
		}
	}
	if edges := sink.edges(); len(edges) != 1 {
		t.Fatalf("emitted edges = %d, want 1 (replay should be deduplicated)", len(edges))
	}
}

func TestCovGitHubSyncACL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/orgs/acme/repos":
			_, _ = w.Write([]byte(`[{"full_name":"acme/app","default_branch":"main"}]`))
		case "/repos/acme/app/collaborators":
			_, _ = w.Write([]byte(`[{"login":"alice","permissions":{"admin":true,"push":true,"pull":true}}]`))
		case "/orgs/acme/teams":
			_, _ = w.Write([]byte(`[{"slug":"core","name":"Core"}]`))
		case "/orgs/acme/teams/core/repos":
			_, _ = w.Write([]byte(`[{"full_name":"acme/app","permissions":{"pull":true}}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	s := &Source{
		org:     "acme",
		apiBase: srv.URL,
		token:   "test-token",
		client:  srv.Client(),
	}
	sink := &collectSink{}
	if err := s.syncACL(context.Background(), sink); err != nil {
		t.Fatalf("syncACL() error: %v", err)
	}
	edges := sink.edges()
	if len(edges) != 2 {
		t.Fatalf("syncACL emitted %d edges, want 2: %+v", len(edges), edges)
	}
	if edges[0].OriginRef != "user:alice" || edges[0].Mode != model.ModeReadWrite || edges[0].Source != model.SignalPolicy {
		t.Fatalf("collaborator edge = %+v", edges[0])
	}
	if edges[1].OriginRef != "team:core" || edges[1].Mode != model.ModeRead || edges[1].Source != model.SignalPolicy {
		t.Fatalf("team edge = %+v", edges[1])
	}
}
