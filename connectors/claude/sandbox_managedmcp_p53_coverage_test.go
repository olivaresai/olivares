// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func boolPtrP53(v bool) *bool { return &v }

func TestDefaultEgressAllowlistAndParseSandboxP53(t *testing.T) {
	list1 := DefaultEgressAllowlist()
	if len(list1) == 0 {
		t.Fatalf("expected non-empty default egress allowlist")
	}
	origFirst := list1[0]
	list1[0] = "mutated.example.com"
	list2 := DefaultEgressAllowlist()
	if list2[0] != origFirst {
		t.Fatalf("DefaultEgressAllowlist returned aliased slice: got %q, want %q", list2[0], origFirst)
	}

	sb, err := parseSandbox([]byte(`{"other":true}`))
	if err != nil || sb != nil {
		t.Fatalf("parseSandbox(absent) = (%+v, %v), want (nil, nil)", sb, err)
	}

	sb, err = parseSandbox([]byte(`{"sandbox":{"failIfUnavailable":false,"allowUnsandboxedCommands":true,"allowedDomains":["api.anthropic.com"]}}`))
	if err != nil || sb == nil {
		t.Fatalf("parseSandbox(valid) = (%+v, %v), want non-nil", sb, err)
	}
	if sb.FailIfUnavailable == nil || *sb.FailIfUnavailable {
		t.Fatalf("expected FailIfUnavailable=false")
	}
	if sb.AllowUnsandboxedCommands == nil || !*sb.AllowUnsandboxedCommands {
		t.Fatalf("expected AllowUnsandboxedCommands=true")
	}

	if _, err := parseSandbox([]byte(`{bad json`)); err == nil {
		t.Fatalf("expected parse error for malformed sandbox settings")
	}
}

func TestSandboxPostureFindingsAndGatherSandboxP53(t *testing.T) {
	at := time.Date(2026, 7, 3, 9, 0, 0, 0, time.UTC)

	if got := SandboxPostureFindings(nil, at); len(got) != 0 {
		t.Fatalf("SandboxPostureFindings(nil) = %+v, want empty", got)
	}

	strict := &SandboxConfig{
		FailIfUnavailable:        boolPtrP53(true),
		AllowUnsandboxedCommands: boolPtrP53(false),
	}
	if got := SandboxPostureFindings(strict, at); len(got) != 0 {
		t.Fatalf("strict sandbox without egress lists yielded %+v, want empty", got)
	}

	weak := &SandboxConfig{
		FailIfUnavailable:        boolPtrP53(false),
		AllowUnsandboxedCommands: boolPtrP53(true),
		AllowedDomains:           []string{"api.anthropic.com"},
		DeniedDomains:            []string{"evil.example.com"},
	}
	findings := SandboxPostureFindings(weak, at)
	if len(findings) != 3 {
		t.Fatalf("weak sandbox findings len = %d, want 3", len(findings))
	}
	if findings[0].Severity != model.SeverityHigh || findings[0].SubjectRef != "allowUnsandboxedCommands" {
		t.Fatalf("finding[0] = %+v, want high allowUnsandboxedCommands", findings[0])
	}
	if findings[1].Severity != model.SeverityMedium || findings[1].SubjectRef != "failIfUnavailable" {
		t.Fatalf("finding[1] = %+v, want medium failIfUnavailable", findings[1])
	}
	if findings[2].Severity != model.SeverityInfo || findings[2].SubjectKind != subjectEgress || !strings.Contains(findings[2].Title, "domain-fronting caveat") {
		t.Fatalf("finding[2] = %+v, want info egress finding with domain-fronting caveat", findings[2])
	}

	managedOnly := &SandboxConfig{AllowManagedDomainsOnly: boolPtrP53(true)}
	if got := SandboxPostureFindings(managedOnly, at); len(got) != 1 || got[0].SubjectKind != subjectEgress {
		t.Fatalf("AllowManagedDomainsOnly=true findings = %+v, want 1 egress finding", got)
	}

	// gatherSandbox: empty path is a no-op.
	var emitted []model.Observation
	dispatch := func(o model.Observation) { emitted = append(emitted, o) }
	src := &Source{}
	src.gatherSandbox(at, dispatch)
	if len(emitted) != 0 {
		t.Fatalf("empty sandboxPath emitted %d observations, want 0", len(emitted))
	}

	// gatherSandbox: missing file emits medium posture finding.
	dir := t.TempDir()
	src.cfg.sandboxPath = filepath.Join(dir, "missing.json")
	src.gatherSandbox(at, dispatch)
	if len(emitted) != 1 {
		t.Fatalf("missing sandbox file emitted %d observations, want 1", len(emitted))
	}
	if f, ok := emitted[0].(model.FindingReport); !ok || f.Severity != model.SeverityMedium || !strings.Contains(f.Title, "not readable") {
		t.Fatalf("unexpected missing file finding: %+v", emitted[0])
	}

	// gatherSandbox: malformed JSON emits medium posture finding.
	emitted = nil
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte("{broken"), 0o600); err != nil {
		t.Fatalf("write bad.json: %v", err)
	}
	src.cfg.sandboxPath = badPath
	src.gatherSandbox(at, dispatch)
	if len(emitted) != 1 {
		t.Fatalf("malformed sandbox file emitted %d observations, want 1", len(emitted))
	}
	if f, ok := emitted[0].(model.FindingReport); !ok || f.Severity != model.SeverityMedium || !strings.Contains(f.Title, "malformed") {
		t.Fatalf("unexpected malformed finding: %+v", emitted[0])
	}

	// gatherSandbox: valid file dispatches posture findings.
	emitted = nil
	goodPath := filepath.Join(dir, "good.json")
	if err := os.WriteFile(goodPath, []byte(`{"sandbox":{"allowUnsandboxedCommands":true}}`), 0o600); err != nil {
		t.Fatalf("write good.json: %v", err)
	}
	src.cfg.sandboxPath = goodPath
	src.gatherSandbox(at, dispatch)
	if len(emitted) != 1 {
		t.Fatalf("valid sandbox file emitted %d observations, want 1", len(emitted))
	}
}

func TestManagedMCPEvaluatePrecedenceP53(t *testing.T) {
	policy := ManagedMCP{
		Allow: MCPMatchSet{
			URLs:        []string{"https://mcp.example.com/sse"},
			Commands:    []string{"/usr/local/bin/mcp-safe"},
			ServerNames: []string{"spoofable-server", "both-allow-and-deny"},
		},
		Deny: MCPMatchSet{
			URLs:        []string{"https://mcp.example.com/blocked"},
			Commands:    []string{"/usr/local/bin/mcp-blocked"},
			ServerNames: []string{"both-allow-and-deny"},
		},
	}

	cases := []struct {
		name       string
		cand       MCPCandidate
		wantAllow  bool
		wantWeak   bool
		wantReason string
	}{
		{
			name:       "deny by url beats allow by command",
			cand:       MCPCandidate{URL: "https://mcp.example.com/blocked", Command: "/usr/local/bin/mcp-safe"},
			wantAllow:  false,
			wantReason: "denied by url",
		},
		{
			name:       "deny by command beats allow by url",
			cand:       MCPCandidate{URL: "https://mcp.example.com/sse", Command: "/usr/local/bin/mcp-blocked"},
			wantAllow:  false,
			wantReason: "denied by command",
		},
		{
			name:       "deny by serverName beats allow by serverName",
			cand:       MCPCandidate{Name: "both-allow-and-deny"},
			wantAllow:  false,
			wantReason: "denied by serverName",
		},
		{
			name:       "allow by exact url",
			cand:       MCPCandidate{Name: "spoofable-server", URL: "https://mcp.example.com/sse"},
			wantAllow:  true,
			wantWeak:   false,
			wantReason: "allowed by url",
		},
		{
			name:       "allow by exact command",
			cand:       MCPCandidate{Name: "spoofable-server", Command: "/usr/local/bin/mcp-safe"},
			wantAllow:  true,
			wantWeak:   false,
			wantReason: "allowed by command",
		},
		{
			name:       "allow by serverName only is weak",
			cand:       MCPCandidate{Name: "spoofable-server"},
			wantAllow:  true,
			wantWeak:   true,
			wantReason: "allowed by serverName",
		},
		{
			name:       "default deny when not in allowlist",
			cand:       MCPCandidate{Name: "unknown", URL: "https://other.example.com"},
			wantAllow:  false,
			wantReason: "not in allowlist",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := policy.Evaluate(tc.cand)
			if d.Allowed != tc.wantAllow || d.WeakServerNameOnly != tc.wantWeak || !strings.Contains(d.Reason, tc.wantReason) {
				t.Fatalf("Evaluate(%+v) = %+v, want allow=%v weak=%v reason~=%q", tc.cand, d, tc.wantAllow, tc.wantWeak, tc.wantReason)
			}
		})
	}
}

func TestParseAndGatherManagedMCPP53(t *testing.T) {
	at := time.Date(2026, 7, 3, 10, 0, 0, 0, time.UTC)

	if _, err := parseManagedMCP([]byte("{invalid")); err == nil {
		t.Fatalf("expected parse error for malformed managed-mcp.json")
	}

	var emitted []model.Observation
	dispatch := func(o model.Observation) { emitted = append(emitted, o) }
	src := &Source{}
	src.gatherManagedMCP(at, dispatch)
	if len(emitted) != 0 {
		t.Fatalf("empty managedMCPPath emitted %d observations, want 0", len(emitted))
	}

	dir := t.TempDir()
	src.cfg.managedMCPPath = filepath.Join(dir, "absent.json")
	src.gatherManagedMCP(at, dispatch)
	if len(emitted) != 1 {
		t.Fatalf("missing managed-mcp.json emitted %d observations, want 1", len(emitted))
	}
	if f, ok := emitted[0].(model.FindingReport); !ok || f.Severity != model.SeverityMedium || !strings.Contains(f.Title, "not readable") {
		t.Fatalf("unexpected missing managed-mcp finding: %+v", emitted[0])
	}

	emitted = nil
	badPath := filepath.Join(dir, "bad-mcp.json")
	if err := os.WriteFile(badPath, []byte("not-json"), 0o600); err != nil {
		t.Fatalf("write bad-mcp.json: %v", err)
	}
	src.cfg.managedMCPPath = badPath
	src.gatherManagedMCP(at, dispatch)
	if len(emitted) != 1 {
		t.Fatalf("malformed managed-mcp.json emitted %d observations, want 1", len(emitted))
	}
	if f, ok := emitted[0].(model.FindingReport); !ok || f.Severity != model.SeverityMedium || !strings.Contains(f.Title, "malformed") {
		t.Fatalf("unexpected malformed managed-mcp finding: %+v", emitted[0])
	}

	emitted = nil
	goodPath := filepath.Join(dir, "managed-mcp.json")
	body := `{"allow":{"urls":["https://a.example.com"],"serverNames":["weak-one","weak-two"]},"deny":{"commands":["/bin/bad"]}}`
	if err := os.WriteFile(goodPath, []byte(body), 0o600); err != nil {
		t.Fatalf("write managed-mcp.json: %v", err)
	}
	src.cfg.managedMCPPath = goodPath
	src.gatherManagedMCP(at, dispatch)
	if len(emitted) != 3 {
		t.Fatalf("valid managed-mcp.json emitted %d observations, want 3 (1 summary + 2 drift)", len(emitted))
	}
	summary, ok := emitted[0].(model.FindingReport)
	if !ok || summary.Kind != "posture" || summary.Severity != model.SeverityInfo || !strings.Contains(summary.Title, "1 exact allow rule(s), 1 deny rule(s), 2 serverName-only allow(s)") {
		t.Fatalf("unexpected summary finding: %+v", emitted[0])
	}
	for i, wantName := range []string{"weak-one", "weak-two"} {
		drift, ok := emitted[i+1].(model.FindingReport)
		if !ok || drift.Kind != "drift" || drift.Severity != model.SeverityMedium || drift.SubjectRef != wantName {
			t.Fatalf("drift[%d] = %+v, want drift medium for %q", i, emitted[i+1], wantName)
		}
	}
}
