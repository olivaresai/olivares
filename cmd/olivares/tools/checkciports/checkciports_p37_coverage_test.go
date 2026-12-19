// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func p37WriteFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

func TestCollectWorkflowsAndActionsP37(t *testing.T) {
	root := t.TempDir()
	wf1 := p37WriteFile(t, filepath.Join(root, ".github", "workflows", "ci.yml"), "name: ci\n")
	wf2 := p37WriteFile(t, filepath.Join(root, ".github", "workflows", "release.yaml"), "name: rel\n")
	act1 := p37WriteFile(t, filepath.Join(root, ".github", "actions", "setup", "action.yml"), "name: setup\n")
	act2 := p37WriteFile(t, filepath.Join(root, ".github", "actions", "nested", "sub", "action.yaml"), "name: sub\n")
	// Non-action file under .github/actions is ignored.
	p37WriteFile(t, filepath.Join(root, ".github", "actions", "setup", "README.md"), "# docs\n")

	files, err := collect(root)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(files) != 4 {
		t.Fatalf("collect returned %d files (%v), want 4", len(files), files)
	}
	want := map[string]bool{wf1: true, wf2: true, act1: true, act2: true}
	for _, f := range files {
		if !want[f] {
			t.Errorf("unexpected collected file: %s", f)
		}
	}

	// Missing .github directory returns empty slice and nil error.
	emptyFiles, err := collect(t.TempDir())
	if err != nil || len(emptyFiles) != 0 {
		t.Errorf("collect(empty) = (%v, %v), want empty nil", emptyFiles, err)
	}
}

func TestCheckFileValidLoopbackPortsAndBlockScalarsP37(t *testing.T) {
	yml := `name: ci
jobs:
  test:
    runs-on: ubuntu-latest
    container:
      image: golang:1.24
      ports:
        - 127.0.0.1::8080/tcp
        - "[::1]::9090/udp"
    services:
      postgres:
        image: postgres:16
        ports:
          - 127.0.0.1::5432
          - "[::1]::65535/sctp"
        options: >-
          --health-cmd "pg_isready -U postgres"
      redis: redis:7
    steps:
      - name: heredoc ports key must not trigger false positive
        run: |
          cat <<EOF
          ports:
            - 5432:5432
          EOF
`
	f := p37WriteFile(t, filepath.Join(t.TempDir(), "ci.yml"), yml)
	findings, entries := checkFile(f)
	if len(findings) != 0 {
		t.Fatalf("expected 0 findings, got %+v", findings)
	}
	if entries != 4 {
		t.Errorf("entries = %d, want 4", entries)
	}
}

func TestCheckFileRefusesBadPortFormsAndMergeKeysP37(t *testing.T) {
	yml := `name: bad
x-defaults: &def
  image: postgres:16
jobs:
  bad_ports:
    services:
      pg:
        <<: *def
        ports:
          - 5432
          - "5432:5432"
          - "127.0.0.1:5432:5432"
          - "127.0.0.1::0"
          - "127.0.0.1::65536"
          - ""
          - null
          - [nested]
  non_seq:
    container:
      image: alpine
      ports: "127.0.0.1::8080"
`
	f := p37WriteFile(t, filepath.Join(t.TempDir(), "bad.yml"), yml)
	findings, entries := checkFile(f)
	if entries != 8 {
		t.Errorf("entries = %d, want 8", entries)
	}
	// Expect: merge key + 8 bad entries + 1 non-sequence ports = 10 findings.
	if len(findings) != 10 {
		t.Fatalf("got %d findings, want 10: %+v", len(findings), findings)
	}
	joined := ""
	for _, fn := range findings {
		joined += fn.msg + "\n"
	}
	for _, substr := range []string{
		"YAML merge key",
		"publishes on every interface",
		"fixed host-port mapping",
		"outside 1-65535",
		"empty ports entry",
		"not a scalar",
		"ports must be a sequence",
	} {
		if !strings.Contains(joined, substr) {
			t.Errorf("findings missing expected message %q:\n%s", substr, joined)
		}
	}
}

func TestCheckFileAliasResolutionAndReadinessUserP37(t *testing.T) {
	yml := `name: aliases
x-port: &badport "5432:5432"
x-ports: &plist
  - *badport
jobs:
  db:
    services:
      pg:
        image: postgres:16
        ports: *plist
        options: >-
          --health-cmd "pg_isready -h 127.0.0.1"
    steps:
      - run: |
          pg_isready \
            -h 127.0.0.1 -U postgres
`
	f := p37WriteFile(t, filepath.Join(t.TempDir(), "alias.yml"), yml)
	findings, entries := checkFile(f)
	if entries != 1 {
		t.Errorf("entries = %d, want 1", entries)
	}
	// Expect 2 findings: resolved alias "5432:5432" + pg_isready without -U (step with continuation has -U).
	if len(findings) != 2 {
		t.Fatalf("got %d findings, want 2: %+v", len(findings), findings)
	}
	hasPort, hasPG := false, false
	for _, fn := range findings {
		if strings.Contains(fn.msg, "fixed host-port mapping") {
			hasPort = true
		}
		if strings.Contains(fn.msg, "pg_isready names no user") {
			hasPG = true
		}
	}
	if !hasPort || !hasPG {
		t.Errorf("findings = %+v, want both port and pg_isready findings", findings)
	}
}

func TestCheckFileUnreadableAndMalformedYAMLP37(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.yml")
	findings, entries := checkFile(missing)
	if entries != 0 || len(findings) != 1 || !strings.Contains(findings[0].msg, "unreadable:") {
		t.Fatalf("missing file findings = (%+v, %d)", findings, entries)
	}

	malformed := p37WriteFile(t, filepath.Join(t.TempDir(), "broken.yml"), "jobs:\n  test: [unclosed\n")
	findings, entries = checkFile(malformed)
	if entries != 0 || len(findings) != 1 || !strings.Contains(findings[0].msg, "cannot decode YAML:") {
		t.Fatalf("malformed YAML findings = (%+v, %d)", findings, entries)
	}
}
