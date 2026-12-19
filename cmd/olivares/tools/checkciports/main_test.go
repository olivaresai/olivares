// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func writeFixture(t *testing.T, root, rel, content string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

func TestCollect(t *testing.T) {
	root := t.TempDir()
	wf1 := writeFixture(t, root, ".github/workflows/ci.yml", "jobs: {}\n")
	wf2 := writeFixture(t, root, ".github/workflows/release.yaml", "jobs: {}\n")
	writeFixture(t, root, ".github/workflows/README.md", "ignored\n")
	act1 := writeFixture(t, root, ".github/actions/setup/action.yml", "name: setup\n")
	act2 := writeFixture(t, root, ".github/actions/nested/deep/action.yaml", "name: deep\n")
	writeFixture(t, root, ".github/actions/setup/helper.yml", "ignored: true\n")

	got, err := collect(root)
	if err != nil {
		t.Fatalf("collect returned error: %v", err)
	}
	want := []string{act2, act1, wf1, wf2}
	if len(got) != len(want) {
		t.Fatalf("collect returned %d files (%v), want %d (%v)", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("collect[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestCollectMissingActionsDir(t *testing.T) {
	root := t.TempDir()
	wf := writeFixture(t, root, ".github/workflows/only.yml", "jobs: {}\n")

	got, err := collect(root)
	if err != nil {
		t.Fatalf("collect returned error: %v", err)
	}
	if len(got) != 1 || got[0] != wf {
		t.Fatalf("collect = %v, want [%s]", got, wf)
	}
}

func TestCheckFileValidPortsAndNoFalsePositives(t *testing.T) {
	root := t.TempDir()
	wf := writeFixture(t, root, ".github/workflows/valid.yml", `name: valid
x-anchors:
  <<: { unused: true }
  pg-port: &pgport "127.0.0.1::5432"
jobs:
  test:
    container:
      image: golang:1.24
      ports:
        - "127.0.0.1::8080/tcp"
        - "[::1]::8443/udp"
    services:
      postgres:
        image: postgres:16
        ports:
          - *pgport
          - "127.0.0.1::5433/sctp"
        options: >-
          --health-cmd "pg_isready -U postgres"
      redis: redis:7
    steps:
      - name: kind manifest in heredoc
        run: |
          cat <<'EOF'
          ports:
            - 5432:5432
            - 8080
          EOF
  shorthand:
    container: alpine:3.20
    steps:
      - run: echo ok
`)

	findings, entries := checkFile(wf)
	if len(findings) != 0 {
		t.Fatalf("expected 0 findings, got %v", findings)
	}
	if entries != 4 {
		t.Fatalf("entries = %d, want 4", entries)
	}
}

func TestCheckFilePortViolations(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantMsg string
	}{
		{
			name: "bare port publishes on all interfaces",
			yaml: `jobs:
  j:
    services:
      pg:
        ports:
          - 5432
`,
			wantMsg: "publishes on every interface of the host",
		},
		{
			name: "bare port with protocol suffix",
			yaml: `jobs:
  j:
    services:
      pg:
        ports:
          - "5432/tcp"
`,
			wantMsg: "publishes on every interface of the host",
		},
		{
			name: "fixed host port mapping",
			yaml: `jobs:
  j:
    services:
      pg:
        ports:
          - "5432:5432"
`,
			wantMsg: "fixed host-port mapping or unmodelled form",
		},
		{
			name: "fixed loopback host port",
			yaml: `jobs:
  j:
    services:
      pg:
        ports:
          - "127.0.0.1:5432:5432"
`,
			wantMsg: "fixed host-port mapping or unmodelled form",
		},
		{
			name: "non-loopback ephemeral port",
			yaml: `jobs:
  j:
    services:
      pg:
        ports:
          - "0.0.0.0::5432"
`,
			wantMsg: "fixed host-port mapping or unmodelled form",
		},
		{
			name: "expression in ports",
			yaml: `jobs:
  j:
    container:
      image: alpine
      ports:
        - "${{ matrix.port }}"
`,
			wantMsg: "fixed host-port mapping or unmodelled form",
		},
		{
			name: "port zero out of range",
			yaml: `jobs:
  j:
    services:
      pg:
        ports:
          - "127.0.0.1::0"
`,
			wantMsg: "is outside 1-65535",
		},
		{
			name: "port 65536 out of range",
			yaml: `jobs:
  j:
    services:
      pg:
        ports:
          - "[::1]::65536"
`,
			wantMsg: "is outside 1-65535",
		},
		{
			name: "empty ports entry",
			yaml: `jobs:
  j:
    services:
      pg:
        ports:
          - ""
`,
			wantMsg: "empty ports entry",
		},
		{
			name: "null ports entry",
			yaml: `jobs:
  j:
    services:
      pg:
        ports:
          - null
`,
			wantMsg: "empty ports entry",
		},
		{
			name: "non-scalar ports entry",
			yaml: `jobs:
  j:
    services:
      pg:
        ports:
          - { host: 5432 }
`,
			wantMsg: "ports entry is not a scalar",
		},
		{
			name: "ports not a sequence",
			yaml: `jobs:
  j:
    services:
      pg:
        ports: "127.0.0.1::5432"
`,
			wantMsg: "ports must be a sequence of loopback ephemeral ports",
		},
		{
			name: "merge key inside service mapping",
			yaml: `defaults: &d
  ports:
    - "5432:5432"
jobs:
  j:
    services:
      pg:
        <<: *d
`,
			wantMsg: "YAML merge key inside a jobs/services/container mapping",
		},
		{
			name: "aliased bad port",
			yaml: `bad: &badport "5432:5432"
jobs:
  j:
    services:
      pg:
        ports:
          - *badport
`,
			wantMsg: "fixed host-port mapping or unmodelled form",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			wf := writeFixture(t, root, ".github/workflows/bad.yml", tc.yaml)
			findings, _ := checkFile(wf)
			if len(findings) == 0 {
				t.Fatalf("expected finding containing %q, got none", tc.wantMsg)
			}
			matched := false
			for _, f := range findings {
				if strings.Contains(f.msg, tc.wantMsg) {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("findings %v do not contain %q", findings, tc.wantMsg)
			}
		})
	}
}

func TestCheckFilePgIsReady(t *testing.T) {
	root := t.TempDir()
	bad := writeFixture(t, root, ".github/workflows/pg-bad.yml", `jobs:
  j:
    services:
      postgres:
        image: postgres:16
        options: >-
          --health-cmd "pg_isready -h 127.0.0.1"
`)
	findings, _ := checkFile(bad)
	if len(findings) != 1 || !strings.Contains(findings[0].msg, "pg_isready names no user") {
		t.Fatalf("expected pg_isready finding, got %v", findings)
	}

	good := writeFixture(t, root, ".github/workflows/pg-good.yml", "jobs:\n  j:\n    steps:\n      - run: |\n          pg_isready \\\n            -U postgres\n")
	findings, _ = checkFile(good)
	if len(findings) != 0 {
		t.Fatalf("expected 0 findings for pg_isready with -U across line continuation, got %v", findings)
	}
}

func TestCheckFileMalformedAndUnreadable(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "does-not-exist.yml")
	findings, entries := checkFile(missing)
	if entries != 0 || len(findings) != 1 || !strings.Contains(findings[0].msg, "unreadable:") {
		t.Fatalf("unexpected result for missing file: findings=%v entries=%d", findings, entries)
	}

	malformed := writeFixture(t, root, ".github/workflows/malformed.yml", "jobs:\n  bad: [\n")
	findings, _ = checkFile(malformed)
	if len(findings) != 1 || !strings.Contains(findings[0].msg, "cannot decode YAML:") {
		t.Fatalf("expected YAML decode finding, got %v", findings)
	}

	multiDoc := writeFixture(t, root, ".github/workflows/multi.yml", `jobs:
  ok:
    services:
      pg:
        ports: ["127.0.0.1::5432"]
---
jobs:
  bad:
    services:
      pg:
        ports: ["5432:5432"]
`)
	findings, entries = checkFile(multiDoc)
	if entries != 2 {
		t.Fatalf("multi-doc entries = %d, want 2", entries)
	}
	if len(findings) != 1 || !strings.Contains(findings[0].msg, "fixed host-port mapping") {
		t.Fatalf("expected 1 finding from second YAML doc, got %v", findings)
	}
}

func TestDerefAliasCycle(t *testing.T) {
	a := &yaml.Node{Kind: yaml.AliasNode, Line: 7}
	a.Alias = a
	got, f := deref("test.yml", a)
	if got != nil || f == nil || !strings.Contains(f.msg, "alias cycle") || f.line != 7 {
		t.Fatalf("expected alias cycle finding at line 7, got node=%v finding=%v", got, f)
	}

	nilNode, nilFinding := deref("test.yml", nil)
	if nilNode != nil || nilFinding != nil {
		t.Fatalf("expected nil, nil for nil input; got %v, %v", nilNode, nilFinding)
	}
}

func TestRunExitCodes(t *testing.T) {
	var stdout, stderr bytes.Buffer

	if code := run("", &stdout, &stderr); code != 2 {
		t.Fatalf("empty root exit = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "CI_PORTS_ROOT is not set") {
		t.Fatalf("unexpected stderr for empty root: %s", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	emptyRoot := t.TempDir()
	if code := run(emptyRoot, &stdout, &stderr); code != 2 {
		t.Fatalf("root without workflows exit = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "no workflow files") {
		t.Fatalf("unexpected stderr for empty workflows: %s", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	goodRoot := t.TempDir()
	writeFixture(t, goodRoot, ".github/workflows/ci.yml", `jobs:
  test:
    services:
      postgres:
        image: postgres:16
        ports:
          - "127.0.0.1::5432"
`)
	if code := run(goodRoot, &stdout, &stderr); code != 0 {
		t.Fatalf("valid root exit = %d, want 0 (stderr=%s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "checkciports: OK") {
		t.Fatalf("unexpected stdout: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	badRoot := t.TempDir()
	writeFixture(t, badRoot, ".github/workflows/ci.yml", `jobs:
  test:
    services:
      postgres:
        ports:
          - "5432:5432"
`)
	if code := run(badRoot, &stdout, &stderr); code != 1 {
		t.Fatalf("bad root exit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "1 finding(s)") {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}
}
