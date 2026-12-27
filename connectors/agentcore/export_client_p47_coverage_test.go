// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package agentcore

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/awssig"
	"github.com/olivaresai/olivares/connectors/internal/keyguard"
)

type stubDoerP47 struct {
	fn func(*http.Request) (*http.Response, error)
}

func (s stubDoerP47) Do(req *http.Request) (*http.Response, error) {
	return s.fn(req)
}

func TestMergeExportItemsAndSortedSetOrNilP47(t *testing.T) {
	if got := sortedSetOrNil(nil); got != nil {
		t.Fatalf("sortedSetOrNil(nil) = %v, want nil", got)
	}
	if got := sortedSetOrNil(map[string]bool{}); got != nil {
		t.Fatalf("sortedSetOrNil(empty) = %v, want nil", got)
	}
	gotSet := sortedSetOrNil(map[string]bool{"b": true, "a": true})
	if strings.Join(gotSet, ",") != "a,b" {
		t.Fatalf("sortedSetOrNil = %v, want [a b]", gotSet)
	}

	items := []ExportItem{
		{
			Kind: exportKindGrant, Tenant: "acme", SubjectKind: "role", SubjectRef: "eng",
			ScopeKind: "workspace", Workspace: "ws1", Effect: exportEffectPermit,
			Perms: []string{"tool:write"},
		},
		{
			Kind: exportKindSourceScope, Tenant: "acme", SubjectKind: "role", SubjectRef: "eng",
			ScopeKind: "workspace", Workspace: "ws1", Effect: exportEffectPermit, Access: "r",
			Sources: []string{"src-b"},
		},
		{
			Kind: " " + exportKindGrant + " ", Tenant: "acme", SubjectKind: "role", SubjectRef: "eng",
			ScopeKind: "WORKSPACE", Workspace: "ws1", Effect: exportEffectPermit,
			Perms: []string{"tool:read", "tool:write"},
		},
	}

	merged := mergeExportItems(items)
	if len(merged) != 2 {
		t.Fatalf("mergeExportItems len = %d, want 2", len(merged))
	}
	if strings.Join(merged[0].Perms, ",") != "tool:read,tool:write" {
		t.Fatalf("merged[0].Perms = %v, want [tool:read tool:write]", merged[0].Perms)
	}
	if merged[0].Models != nil || merged[0].Sources != nil {
		t.Fatalf("absent lists should remain nil, got models=%v sources=%v", merged[0].Models, merged[0].Sources)
	}
	if merged[1].Kind != exportKindSourceScope || strings.Join(merged[1].Sources, ",") != "src-b" {
		t.Fatalf("unexpected second merged group: %+v", merged[1])
	}
}

func TestActionsForItemAndUnionMappedActionsP47(t *testing.T) {
	m := ExportMapping{
		PermActions:       map[string][]string{"p1": {"b", "", "a"}, "p2": {"a", "c"}},
		ModelActions:      map[string][]string{"m1": {"invokeModel"}},
		SourceActions:     map[string][]string{"s1": {"readData", "writeData"}},
		SourceReadActions: map[string][]string{"s1": {"readData"}},
	}

	if got := unionMappedActions([]string{"p1", "p2"}, m.PermActions); strings.Join(got, ",") != "a,b,c" {
		t.Fatalf("unionMappedActions = %v, want [a b c]", got)
	}
	if got := mapKeys(map[string]bool{"z": true, "a": true}); strings.Join(got, ",") != "a,z" {
		t.Fatalf("mapKeys = %v, want [a z]", got)
	}

	// Grant success and missing mapping.
	acts, reason := actionsForItem(ExportItem{Kind: exportKindGrant, Perms: []string{"p1"}}, m)
	if reason != "" || strings.Join(acts, ",") != "a,b" {
		t.Fatalf("grant actions = (%v, %q)", acts, reason)
	}
	if _, reason := actionsForItem(ExportItem{Kind: exportKindGrant, Perms: []string{"missing"}}, m); reason != reasonNoActionMapping {
		t.Fatalf("missing grant reason = %q, want %q", reason, reasonNoActionMapping)
	}

	// ModelAccess success and missing mapping.
	acts, reason = actionsForItem(ExportItem{Kind: exportKindModelAccess, Models: []string{"m1"}}, m)
	if reason != "" || strings.Join(acts, ",") != "invokeModel" {
		t.Fatalf("model_access actions = (%v, %q)", acts, reason)
	}
	if _, reason := actionsForItem(ExportItem{Kind: exportKindModelAccess, Models: []string{"none"}}, m); reason != reasonNoActionMapping {
		t.Fatalf("missing model_access reason = %q, want %q", reason, reasonNoActionMapping)
	}

	// SourceScope r / rw / missing read-only / bad access.
	acts, reason = actionsForItem(ExportItem{Kind: exportKindSourceScope, Access: "r", Sources: []string{"s1"}}, m)
	if reason != "" || strings.Join(acts, ",") != "readData" {
		t.Fatalf("source_scope r = (%v, %q)", acts, reason)
	}
	if _, reason := actionsForItem(ExportItem{Kind: exportKindSourceScope, Access: "r", Sources: []string{"s1", "s2"}}, m); reason != reasonNoReadOnlyActions {
		t.Fatalf("source_scope r missing source reason = %q, want %q", reason, reasonNoReadOnlyActions)
	}
	acts, reason = actionsForItem(ExportItem{Kind: exportKindSourceScope, Access: "rw", Sources: []string{"s1"}}, m)
	if reason != "" || strings.Join(acts, ",") != "readData,writeData" {
		t.Fatalf("source_scope rw = (%v, %q)", acts, reason)
	}
	if _, reason := actionsForItem(ExportItem{Kind: exportKindSourceScope, Access: "admin", Sources: []string{"s1"}}, m); reason != reasonBadSourceAccess {
		t.Fatalf("bad source access reason = %q, want %q", reason, reasonBadSourceAccess)
	}

	// Unknown kind.
	if _, reason := actionsForItem(ExportItem{Kind: "other"}, m); reason != reasonBadKind {
		t.Fatalf("bad kind reason = %q, want %q", reason, reasonBadKind)
	}
}

func TestRenderStatementPolicyNameAndIdentityHashP47(t *testing.T) {
	stmt := renderAgentCoreStatement(
		exportEffectPermit,
		[]string{"InvokeTool", "ReadTool"},
		"arn:aws:bedrock-agentcore:us-east-1:111122223333:gateway/gw-1",
		ClaimBinding{Tag: "dept", Value: "security"},
	)
	for _, want := range []string{
		"permit(",
		"principal is AgentCore::OAuthUser",
		`AgentCore::Action::"InvokeTool", AgentCore::Action::"ReadTool"`,
		`resource == AgentCore::Gateway::"arn:aws:bedrock-agentcore:us-east-1:111122223333:gateway/gw-1"`,
		`principal.getTag("dept") == "security"`,
	} {
		if !strings.Contains(stmt, want) {
			t.Errorf("rendered statement missing %q:\n%s", want, stmt)
		}
	}

	base := ExportItem{
		Kind: exportKindSourceScope, Tenant: "acme-corp", SubjectKind: "role", SubjectRef: "analyst",
		ScopeKind: "workspace", Workspace: "ws1", Effect: exportEffectPermit, Access: "r",
	}
	rw := base
	rw.Access = "rw"
	gw := "arn:aws:bedrock-agentcore:us-east-1:111122223333:gateway/gw-1"

	hR := exportIdentityHash(base, gw, exportEffectPermit)
	hRW := exportIdentityHash(rw, gw, exportEffectPermit)
	if len(hR) != 64 || hR == hRW {
		t.Fatalf("expected distinct 64-hex identity hashes for r vs rw: %q vs %q", hR, hRW)
	}

	name := exportPolicyName(base, gw, exportEffectPermit)
	if !strings.HasPrefix(name, "olv_acme_corp_ss_") || len(name) != len("olv_acme_corp_ss_")+10 {
		t.Fatalf("unexpected exportPolicyName: %q", name)
	}
}

func TestClientDoAndAgentCoreHelpersP47(t *testing.T) {
	if got := firstNonEmpty("", "a", "b"); got != "a" {
		t.Fatalf("firstNonEmpty = %q, want a", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("firstNonEmpty all empty = %q, want empty", got)
	}

	fixed := time.Date(2026, 6, 11, 10, 0, 0, 0, time.UTC)
	src := New()
	src.endpoint = "https://bedrock-agentcore-control.us-east-1.amazonaws.com"
	src.region = "us-east-1"
	src.creds = awssig.Creds{AKID: "AKIA" + "EXAMPLE000000001", Secret: "example-" + "secret-value-not-real"}
	src.now = func() time.Time { return fixed }
	if !src.clock().Equal(fixed) {
		t.Fatalf("clock() = %v, want %v", src.clock(), fixed)
	}

	// Default doer falls back to http.DefaultClient when nil.
	defaultCli := src.newClient()
	if defaultCli.doer != keyguard.DefaultClient {
		t.Fatal("expected newClient to default doer to http.DefaultClient")
	}

	// postJSON and getJSON success + nil out + error paths.
	var lastMethod, lastPath, lastQuery, lastContentType string
	src.doer = stubDoerP47{fn: func(req *http.Request) (*http.Response, error) {
		lastMethod = req.Method
		lastPath = req.URL.Path
		lastQuery = req.URL.RawQuery
		lastContentType = req.Header.Get("Content-Type")
		switch req.URL.Path {
		case "/identities/ListTest":
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
			}, nil
		case "/policies":
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"count":2}`)),
			}, nil
		case "/bad-json":
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{bad`)),
			}, nil
		case "/denied":
			return &http.Response{
				StatusCode: http.StatusForbidden,
				Body:       io.NopCloser(strings.NewReader(`access denied`)),
			}, nil
		default:
			return nil, errors.New("network unreachable")
		}
	}}
	cli := src.newClient()

	var postOut struct {
		OK bool `json:"ok"`
	}
	if err := cli.postJSON(context.Background(), "ListTest", map[string]string{"a": "b"}, &postOut); err != nil {
		t.Fatalf("postJSON: %v", err)
	}
	if !postOut.OK || lastMethod != http.MethodPost || lastPath != "/identities/ListTest" || lastContentType != "application/json" {
		t.Fatalf("unexpected postJSON state: out=%+v method=%s path=%s ct=%s", postOut, lastMethod, lastPath, lastContentType)
	}

	var getOut struct {
		Count int `json:"count"`
	}
	if err := cli.getJSON(context.Background(), "/policies", url.Values{"maxResults": {"10"}}, &getOut); err != nil {
		t.Fatalf("getJSON: %v", err)
	}
	if getOut.Count != 2 || lastMethod != http.MethodGet || lastQuery != "maxResults=10" {
		t.Fatalf("unexpected getJSON state: out=%+v method=%s query=%s", getOut, lastMethod, lastQuery)
	}

	// Nil out discards body cleanly.
	if err := cli.getJSON(context.Background(), "/policies", nil, nil); err != nil {
		t.Fatalf("getJSON(nil out): %v", err)
	}

	// Invalid JSON returns decode error.
	if err := cli.getJSON(context.Background(), "/bad-json", nil, &getOut); err == nil || !strings.Contains(err.Error(), "decode GET /bad-json") {
		t.Fatalf("expected decode error, got %v", err)
	}

	// Non-2xx returns typed *apiError.
	err := cli.getJSON(context.Background(), "/denied", nil, &getOut)
	var ae *apiError
	if !errors.As(err, &ae) || ae.UpstreamStatus() != http.StatusForbidden || !strings.Contains(ae.Error(), "status 403") {
		t.Fatalf("expected *apiError 403, got %v", err)
	}

	// Transport error propagates.
	if err := cli.getJSON(context.Background(), "/boom", nil, &getOut); err == nil || !strings.Contains(err.Error(), "network unreachable") {
		t.Fatalf("expected transport error, got %v", err)
	}
}
