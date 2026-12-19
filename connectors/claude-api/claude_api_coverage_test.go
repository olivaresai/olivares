// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeapi

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

type covClaudeDoerFunc func(*http.Request) (*http.Response, error)

func (f covClaudeDoerFunc) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

type covErrReader struct{}

func (covErrReader) Read([]byte) (int, error) { return 0, errors.New("boom read") }
func (covErrReader) Close() error             { return nil }

func TestCovClaudeAPIShadowAuthFinding(t *testing.T) {
	at := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	// Unattributable actor returns ok=false.
	if _, ok := shadowAuthFinding(claudeCodeRecord{Date: "2026-06-15", CustomerType: "api"}, at); ok {
		t.Fatal("shadowAuthFinding(empty actor) returned ok=true, want false")
	}

	// Email actor produces governance medium finding with deterministic DetailHash.
	rec := claudeCodeRecord{
		Date:           "2026-06-15",
		CustomerType:   "api",
		OrganizationID: "org-1",
		Actor:          claudeCodeActor{Type: "user_actor", EmailAddress: "dev@example.com"},
	}
	f1, ok := shadowAuthFinding(rec, at)
	if !ok {
		t.Fatal("shadowAuthFinding(email) returned ok=false")
	}
	if f1.Kind != findingKindGovernance || f1.Severity != model.SeverityMedium || f1.SubjectKind != subjectClaudeCodeDeveloper || f1.SubjectRef != "dev@example.com" {
		t.Fatalf("unexpected finding: %+v", f1)
	}
	if !strings.Contains(f1.Title, "dev@example.com") || f1.DetailHash == "" || !f1.OccurredAt.Equal(at) {
		t.Fatalf("unexpected finding metadata: %+v", f1)
	}

	// Changing Date changes DetailHash.
	rec2 := rec
	rec2.Date = "2026-06-16"
	f2, ok := shadowAuthFinding(rec2, at)
	if !ok || f2.DetailHash == f1.DetailHash {
		t.Fatalf("expected different DetailHash for different date: %q vs %q", f1.DetailHash, f2.DetailHash)
	}

	// APIKeyName fallback when EmailAddress is empty.
	recKey := claudeCodeRecord{
		Date:         "2026-06-15",
		CustomerType: "api",
		Actor:        claudeCodeActor{Type: "api_actor", APIKeyName: "ci-runner-key"},
	}
	fk, ok := shadowAuthFinding(recKey, at)
	if !ok || fk.SubjectRef != "ci-runner-key" {
		t.Fatalf("APIKeyName fallback finding = (%+v, %v)", fk, ok)
	}
}

func TestCovClaudeAPIClaudeCodeHelpers(t *testing.T) {
	ta := claudeCodeToolActions{
		Edit:         claudeCodeToolTally{Accepted: 3, Rejected: 1},
		MultiEdit:    claudeCodeToolTally{Accepted: 4, Rejected: 2},
		Write:        claudeCodeToolTally{Accepted: 5, Rejected: 3},
		NotebookEdit: claudeCodeToolTally{Accepted: 6, Rejected: 4},
	}
	if got := ta.accepted(); got != 18 {
		t.Fatalf("accepted() = %d, want 18", got)
	}
	if got := ta.rejected(); got != 10 {
		t.Fatalf("rejected() = %d, want 10", got)
	}

	// Actor ref prefers EmailAddress over APIKeyName.
	if got := (claudeCodeActor{EmailAddress: "a@example.com", APIKeyName: "k"}).ref(); got != "a@example.com" {
		t.Fatalf("ref() = %q, want a@example.com", got)
	}
	if got := (claudeCodeActor{APIKeyName: "k"}).ref(); got != "k" {
		t.Fatalf("ref() = %q, want k", got)
	}
	if got := (claudeCodeActor{}).ref(); got != "" {
		t.Fatalf("ref() = %q, want empty", got)
	}
}

func TestCovClaudeAPISigV4Doer(t *testing.T) {
	fixedNow := func() time.Time { return time.Date(2026, 6, 15, 12, 30, 0, 0, time.UTC) }

	var capturedReq *http.Request
	var capturedBody []byte
	inner := covClaudeDoerFunc(func(req *http.Request) (*http.Response, error) {
		capturedReq = req
		if req.Body != nil {
			b, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}
			capturedBody = b
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
		}, nil
	})

	doer := NewSigV4Doer(inner, "AKIA"+"EXAMPLE123456", "test-secret-key", "test-session-token", "aws-"+"external-anthropic", "us-east-1", fixedNow)

	payload := []byte(`{"model":"claude-sonnet-4-6","max_tokens":16}`)
	req, err := http.NewRequest(http.MethodPost, "https://anthropic.us-east-1.amazonaws.com/v1/messages", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("x-api-key", "must-be-stripped")

	resp, err := doer.Do(req)
	if err != nil {
		t.Fatalf("sigV4Doer.Do() error: %v", err)
	}
	_ = resp.Body.Close()

	if capturedReq.Header.Get("x-api-key") != "" {
		t.Fatalf("x-api-key was not stripped: %q", capturedReq.Header.Get("x-api-key"))
	}
	if auth := capturedReq.Header.Get("Authorization"); !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 ") {
		t.Fatalf("Authorization = %q, want AWS4-HMAC-SHA256 prefix", auth)
	}
	if capturedReq.Header.Get("X-Amz-Date") != "20260615T123000Z" {
		t.Fatalf("X-Amz-Date = %q, want 20260615T123000Z", capturedReq.Header.Get("X-Amz-Date"))
	}
	if capturedReq.Header.Get("X-Amz-Security-Token") != "test-session-token" {
		t.Fatalf("X-Amz-Security-Token = %q, want test-session-token", capturedReq.Header.Get("X-Amz-Security-Token"))
	}
	if string(capturedBody) != string(payload) {
		t.Fatalf("forwarded body = %q, want %q", string(capturedBody), string(payload))
	}
	if capturedReq.GetBody == nil {
		t.Fatal("expected GetBody to be populated for replayable body")
	}
	replayed, err := capturedReq.GetBody()
	if err != nil {
		t.Fatalf("GetBody() error: %v", err)
	}
	replayedBytes, _ := io.ReadAll(replayed)
	_ = replayed.Close()
	if string(replayedBytes) != string(payload) {
		t.Fatalf("GetBody() bytes = %q, want %q", string(replayedBytes), string(payload))
	}

	// Nil body (GET) signs cleanly.
	getReq, _ := http.NewRequest(http.MethodGet, "https://anthropic.us-east-1.amazonaws.com/v1/models", nil)
	if resp, err := doer.Do(getReq); err != nil {
		t.Fatalf("sigV4Doer.Do(GET) error: %v", err)
	} else {
		_ = resp.Body.Close()
	}

	// Body read failure returns error without calling inner.
	badReq, _ := http.NewRequest(http.MethodPost, "https://anthropic.us-east-1.amazonaws.com/v1/messages", covErrReader{})
	if _, err := doer.Do(badReq); err == nil {
		t.Fatal("expected body read error, got nil")
	}
}

func TestCovClaudeAPIMCPCoverageDigest(t *testing.T) {
	// Nil MCP returns MCPEgressError with MCPDenyCoverageUnavailable.
	if _, err := MCPCoverageDigest(ServerToolEgressInput{}); err == nil {
		t.Fatal("expected error for nil MCP, got nil")
	} else {
		var mcpErr *MCPEgressError
		if !errors.As(err, &mcpErr) || mcpErr.Code != MCPDenyCoverageUnavailable {
			t.Fatalf("error = %v, want *MCPEgressError(%s)", err, MCPDenyCoverageUnavailable)
		}
	}

	base := ServerToolEgressInput{
		Tenant:   "tenant-a",
		ActorRef: "agent-1",
		MCP: &MCPEgressRequest{
			Coverage: MCPEgressCoverage{
				Version: MCPEgressVersion,
				Nonce:   [32]byte{1, 2, 3},
			},
			Destinations: []MCPDestination{
				{ServerIndex: 0, ToolIndex: 0, Origin: "https://mcp.example.com:443"},
			},
		},
	}

	d1, err := MCPCoverageDigest(base)
	if err != nil {
		t.Fatalf("MCPCoverageDigest(base) error: %v", err)
	}

	// Changing Coverage.Digest itself does not alter the computed digest.
	withDigest := base
	covCopy := *base.MCP
	covCopy.Coverage.Digest = [32]byte{9, 9, 9}
	withDigest.MCP = &covCopy
	dSame, err := MCPCoverageDigest(withDigest)
	if err != nil || dSame != d1 {
		t.Fatalf("Coverage.Digest altered result: %x vs %x (err=%v)", dSame, d1, err)
	}

	// Changing UnbindableAgent or Tenant changes the digest.
	diffUnbindable := base
	diffUnbindable.UnbindableAgent = true
	if d2, err := MCPCoverageDigest(diffUnbindable); err != nil || d2 == d1 {
		t.Fatalf("UnbindableAgent did not change digest: %x vs %x (err=%v)", d2, d1, err)
	}

	diffTenant := base
	diffTenant.Tenant = "tenant-b"
	if d3, err := MCPCoverageDigest(diffTenant); err != nil || d3 == d1 {
		t.Fatalf("Tenant did not change digest: %x vs %x (err=%v)", d3, d1, err)
	}
}
