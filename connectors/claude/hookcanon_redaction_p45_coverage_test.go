// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claude

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk/model"
)

func strAttrP45(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{
		Key:   k,
		Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}},
	}
}

func TestCanonicalizeHookPayloadPathsWithP45(t *testing.T) {
	t.Parallel()

	// Non-JSON or missing tool_input returns body unchanged.
	raw := []byte("not-json")
	got, err := canonicalizeHookPayloadPathsWith(context.Background(), raw, hookPathCalls{})
	if err != nil || string(got) != string(raw) {
		t.Fatalf("invalid json: got (%q, %v), want unchanged", got, err)
	}

	noToolInput := []byte(`{"hook_event_name":"PreToolUse"}`)
	got, err = canonicalizeHookPayloadPathsWith(context.Background(), noToolInput, hookPathCalls{})
	if err != nil || string(got) != string(noToolInput) {
		t.Fatalf("missing tool_input: got (%q, %v), want unchanged", got, err)
	}

	// Relative paths and empty strings are left untouched.
	relBody := []byte(`{"tool_input":{"file_path":"relative/a.go","notebook_path":""}}`)
	got, err = canonicalizeHookPayloadPathsWith(context.Background(), relBody, hookPathCalls{})
	if err != nil || string(got) != string(relBody) {
		t.Fatalf("relative path: got (%q, %v), want unchanged", got, err)
	}

	// Absolute symlinked ancestor rewrites both file_path and notebook_path.
	calls := hookPathCalls{
		lstat: func(p string) (os.FileInfo, error) {
			if p == "/var/link" || p == "/var/nb" {
				return nil, nil
			}
			return nil, os.ErrNotExist
		},
		evalSymlinks: func(p string) (string, error) {
			switch p {
			case "/var/link":
				return "/real/dir", nil
			case "/var/nb":
				return "/real/nb", nil
			default:
				return p, nil
			}
		},
	}
	in := []byte(`{"tool_input":{"file_path":"/var/link/sub/new.txt","notebook_path":"/var/nb/a.ipynb"}}`)
	got, err = canonicalizeHookPayloadPathsWith(context.Background(), in, calls)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var parsed map[string]map[string]string
	if err := json.Unmarshal(got, &parsed); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if parsed["tool_input"]["file_path"] != filepath.Join("/real/dir", "sub", "new.txt") {
		t.Fatalf("file_path = %q", parsed["tool_input"]["file_path"])
	}
	if parsed["tool_input"]["notebook_path"] != filepath.Join("/real/nb", "a.ipynb") {
		t.Fatalf("notebook_path = %q", parsed["tool_input"]["notebook_path"])
	}
}

func TestCanonicalizeExistingAncestorPathErrorsP45(t *testing.T) {
	t.Parallel()

	// Context already canceled.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := canonicalizeExistingAncestorPathWith(ctx, "/tmp/x", hookPathCalls{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ctx: got %v, want context.Canceled", err)
	}

	// Non-ENOENT lstat error propagates.
	permErr := errors.New("permission denied")
	calls := hookPathCalls{
		lstat: func(string) (os.FileInfo, error) { return nil, permErr },
	}
	if _, _, err := canonicalizeExistingAncestorPathWith(context.Background(), "/a/b", calls); !errors.Is(err, permErr) {
		t.Fatalf("lstat error: got %v, want %v", err, permErr)
	}

	// EvalSymlinks error propagates.
	evalErr := errors.New("symlink loop")
	calls = hookPathCalls{
		lstat:        func(string) (os.FileInfo, error) { return nil, nil },
		evalSymlinks: func(string) (string, error) { return "", evalErr },
	}
	if _, _, err := canonicalizeExistingAncestorPathWith(context.Background(), "/a/b", calls); !errors.Is(err, evalErr) {
		t.Fatalf("evalSymlinks error: got %v, want %v", err, evalErr)
	}

	// Unchanged canonical path reports didChange=false.
	calls = hookPathCalls{
		lstat:        func(string) (os.FileInfo, error) { return nil, nil },
		evalSymlinks: func(p string) (string, error) { return p, nil },
	}
	canon, changed, err := canonicalizeExistingAncestorPathWith(context.Background(), "/a/b/../c", calls)
	if err != nil || changed || canon != "/a/c" {
		t.Fatalf("unchanged path: got (%q, %v, %v), want (/a/c, false, nil)", canon, changed, err)
	}
}

func TestParseRedactionPolicyAndSelfAuditP45(t *testing.T) {
	t.Parallel()

	p, honored := parseRedaction("   ")
	if len(honored) != 0 || p.summary() != "structural-only" {
		t.Fatalf("empty list: honored=%v summary=%q", honored, p.summary())
	}
	if p.allows(capUserPrompts) || p.allows("unknown_category") {
		t.Fatalf("empty policy should deny all categories")
	}

	p, honored = parseRedaction(" raw_api_bodies , USER_PROMPTS , bogus_flag , tool_details , tool_content ")
	wantHonored := []string{capRawAPIBodies, capToolContent, capToolDetails, capUserPrompts}
	if !reflect.DeepEqual(honored, wantHonored) {
		t.Fatalf("honored = %v, want %v", honored, wantHonored)
	}
	for _, cat := range allCaptureCategories {
		if !p.allows(cat) {
			t.Fatalf("expected policy to allow %q", cat)
		}
	}
	wantSummary := "structural+user_prompts+tool_details+tool_content+raw_api_bodies"
	if got := p.summary(); got != wantSummary {
		t.Fatalf("summary = %q, want %q", got, wantSummary)
	}

	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	f := p.selfAuditFinding(at)
	if f.Kind != "self_audit" || f.Severity != model.SeverityLow || f.SubjectKind != "connector" || f.SubjectRef != Name {
		t.Fatalf("unexpected finding header: %+v", f)
	}
	if !strings.Contains(f.Title, wantSummary) {
		t.Fatalf("finding title %q missing posture %q", f.Title, wantSummary)
	}
	if f.DetailHash != redact.Hash("redaction|"+wantSummary) || !f.OccurredAt.Equal(at) {
		t.Fatalf("unexpected finding hash/time: %+v", f)
	}
}

func TestGenAIDialectDetectionAndHelpersP45(t *testing.T) {
	t.Parallel()

	for _, evt := range []string{
		evtGenAISystemMessage,
		evtGenAIUserMessage,
		evtGenAIAssistantMessage,
		evtGenAIToolMessage,
		evtGenAIChoice,
	} {
		if !isGenAIPerMessageEvent(evt) {
			t.Fatalf("expected %q to be per-message event", evt)
		}
	}
	if isGenAIPerMessageEvent(evtGenAIOpDetails) || isGenAIPerMessageEvent("other") {
		t.Fatalf("unexpected per-message event match")
	}

	// isLegacyIndexedKey requires digit after prefix; gen_ai.prompt.name (MCP) is not legacy.
	if !isLegacyIndexedKey("gen_ai.prompt.0.role") || !isLegacyIndexedKey("gen_ai.completion.12.content") {
		t.Fatalf("expected indexed legacy keys to match")
	}
	if isLegacyIndexedKey("gen_ai.prompt.name") || isLegacyIndexedKey("gen_ai.prompt.") || isLegacyIndexedKey("other.0.x") {
		t.Fatalf("non-legacy key matched as legacy")
	}

	// Precedence: current v1.37+ wins over legacy markers.
	mixed := newAttrs([]*commonpb.KeyValue{
		strAttrP45(attrGenAIInputMessages, "[redacted]"),
		strAttrP45(attrTraceloopSpanKind, "workflow"),
	})
	if got := detectGenAIDialect(mixed, ""); got != genAIDialectCurrent {
		t.Fatalf("mixed dialect = %q, want %q", got, genAIDialectCurrent)
	}

	// Legacy markers win over gen_ai.system (v1.36).
	legacy := newAttrs([]*commonpb.KeyValue{
		strAttrP45(attrGenAISystem, "OpenAI"),
		strAttrP45(attrLegacyVendor, "openai"),
	})
	if got := detectGenAIDialect(legacy, ""); got != genAIDialectLegacy {
		t.Fatalf("legacy dialect = %q, want %q", got, genAIDialectLegacy)
	}

	// v1.36 per-message event with no attributes detects v1.36.
	if got := detectGenAIDialect(attrs{}, evtGenAIUserMessage); got != genAIDialectV136 {
		t.Fatalf("v1.36 event dialect = %q, want %q", got, genAIDialectV136)
	}

	// No distinguishing markers defaults to current pin.
	if got := detectGenAIDialect(attrs{}, ""); got != genAIDialectCurrent {
		t.Fatalf("default dialect = %q, want %q", got, genAIDialectCurrent)
	}
}
