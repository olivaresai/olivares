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

func writeFile(t *testing.T, root, rel, content string) string {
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

const validGoReleaser = `signs:
  - id: checksums
    cmd: bash
    args:
      - scripts/cosign-verified.sh
      - sign-blob
      - --yes
docker_signs:
  - id: images
    cmd: bash
    args:
      - scripts/cosign-verified.sh
      - sign
      - --yes
`

func TestRunValidRepo(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".goreleaser.yaml", validGoReleaser)
	writeFile(t, root, ".github/workflows/release.yml", `name: release
jobs:
  sign-release:
    steps:
      - uses: sigstore/cosign-installer@6f9f17788090df1f26f669e9d70d6ae9567deba6
      - run: bash scripts/assert-cosign-binary.sh
      - run: |
          # cosign sign --yes should be ignored in comments
          cosign version
          bash scripts/cosign-verified.sh sign-blob --yes artifact.tar.gz
  conditional-sign:
    steps:
      - if: startsWith(github.ref, 'refs/tags/')
        uses: ./.github/actions/install-cosign
      - if: startsWith(github.ref, 'refs/tags/')
        run: bash scripts/assert-cosign-binary.sh
`)

	var stdout, stderr bytes.Buffer
	if code := run(root, &stdout, &stderr); code != 0 {
		t.Fatalf("run() = %d, want 0 (stderr=%s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "cosign-wiring: OK") {
		t.Fatalf("unexpected stdout: %s", stdout.String())
	}
}

func TestCheckGoReleaserViolations(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		missing bool
		wantMsg string
	}{
		{
			name:    "missing goreleaser file",
			missing: true,
			wantMsg: "cannot read or parse",
		},
		{
			name:    "missing signs and docker_signs blocks",
			yaml:    "project_name: demo\n",
			wantMsg: "no `signs:` block at all",
		},
		{
			name: "non-sequence signs block",
			yaml: `signs: "nope"
docker_signs: []
`,
			wantMsg: "`signs:` is not a sequence",
		},
		{
			name: "missing scalar cmd",
			yaml: `signs:
  - id: bad
docker_signs: []
`,
			wantMsg: "has no scalar `cmd:`",
		},
		{
			name: "cmd is not bash",
			yaml: `signs:
  - id: direct
    cmd: cosign
    args: [sign-blob]
docker_signs: []
`,
			wantMsg: "it must be `bash`",
		},
		{
			name: "cmd bash without args",
			yaml: `signs:
  - id: noargs
    cmd: bash
docker_signs: []
`,
			wantMsg: "has cmd `bash` but no `args:`",
		},
		{
			name: "args[0] is not launcher",
			yaml: `signs:
  - id: wrongwrapper
    cmd: bash
    args:
      - scripts/other.sh
      - sign-blob
docker_signs: []
`,
			wantMsg: "want `bash scripts/cosign-verified.sh`",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if !tc.missing {
				writeFile(t, root, ".goreleaser.yaml", tc.yaml)
			}
			findings = nil
			checkGoReleaser(root)
			if len(findings) == 0 {
				t.Fatalf("expected finding containing %q, got none", tc.wantMsg)
			}
			found := false
			for _, f := range findings {
				if strings.Contains(f.msg, tc.wantMsg) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("findings %v do not contain %q", findings, tc.wantMsg)
			}
		})
	}
}

func TestCheckWorkflowsViolations(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		noDir   bool
		wantMsg string
	}{
		{
			name:    "missing workflows directory",
			noDir:   true,
			wantMsg: "no workflows directory",
		},
		{
			name:    "malformed workflow YAML",
			yaml:    "jobs:\n  broken: [\n",
			wantMsg: "cannot read or parse",
		},
		{
			name: "bare cosign sign bypass",
			yaml: `jobs:
  pub:
    steps:
      - run: cosign sign --yes ghcr.io/org/img:v1
`,
			wantMsg: "runs a publication-capable cosign command without the launcher",
		},
		{
			name: "verified pathname bypass",
			yaml: `jobs:
  pub:
    steps:
      - run: '"$OLIVARES_COSIGN_BIN" sign-blob --yes foo.tar.gz'
`,
			wantMsg: "runs a publication-capable cosign command without the launcher",
		},
		{
			name: "braced verified pathname bypass",
			yaml: `jobs:
  pub:
    steps:
      - run: ${OLIVARES_COSIGN_BIN} attest-blob --yes foo.tar.gz
`,
			wantMsg: "runs a publication-capable cosign command without the launcher",
		},
		{
			name: "installer without assertion",
			yaml: `jobs:
  pub:
    steps:
      - uses: sigstore/cosign-installer@6f9f17788090df1f26f669e9d70d6ae9567deba6
      - run: echo done
`,
			wantMsg: "installs cosign but never runs scripts/assert-cosign-binary.sh",
		},
		{
			name: "conditional installer with unconditional assertion",
			yaml: `jobs:
  pub:
    steps:
      - if: github.event_name == 'release'
        uses: sigstore/cosign-installer@6f9f17788090df1f26f669e9d70d6ae9567deba6
      - run: bash scripts/assert-cosign-binary.sh
`,
			wantMsg: "no assertion step carries the same condition",
		},
		{
			name: "unconditional local installer with conditional assertion",
			yaml: `jobs:
  pub:
    steps:
      - uses: ./.github/actions/install-cosign
      - if: github.event_name == 'release'
        run: bash scripts/assert-cosign-binary.sh
`,
			wantMsg: "installs cosign under no condition but no assertion step carries the same condition",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if !tc.noDir {
				writeFile(t, root, ".github/workflows/test.yml", tc.yaml)
			}
			findings = nil
			checkWorkflows(root)
			if len(findings) == 0 {
				t.Fatalf("expected finding containing %q, got none", tc.wantMsg)
			}
			found := false
			for _, f := range findings {
				if strings.Contains(f.msg, tc.wantMsg) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("findings %v do not contain %q", findings, tc.wantMsg)
			}
		})
	}
}

func TestDecodeOneAndYAMLHelpers(t *testing.T) {
	root := t.TempDir()

	emptyPath := writeFile(t, root, "empty.yml", "")
	if _, err := decodeOne(emptyPath); err == nil || !strings.Contains(err.Error(), "empty document") {
		t.Fatalf("expected empty document error, got %v", err)
	}

	seqPath := writeFile(t, root, "seq.yml", "- one\n- two\n")
	if _, err := decodeOne(seqPath); err == nil || !strings.Contains(err.Error(), "not a mapping") {
		t.Fatalf("expected not a mapping error, got %v", err)
	}

	cyc := &yaml.Node{Kind: yaml.AliasNode}
	cyc.Alias = cyc
	if got := deref(cyc); got != nil {
		t.Fatalf("expected nil for alias cycle, got %v", got)
	}

	aliasPath := writeFile(t, root, "alias.yml", "a: &v hello\nb: *v\n")
	doc, err := decodeOne(aliasPath)
	if err != nil {
		t.Fatalf("decodeOne failed: %v", err)
	}
	if n := mapValue(doc, "b"); n == nil || n.Value != "hello" {
		t.Fatalf("mapValue(b) = %v, want hello", n)
	}
}

func TestRunExitCodeOneOnFindings(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".goreleaser.yaml", validGoReleaser)
	writeFile(t, root, ".github/workflows/bad.yml", `jobs:
  pub:
    steps:
      - run: cosign upload blob foo
`)
	var stdout, stderr bytes.Buffer
	if code := run(root, &stdout, &stderr); code != 1 {
		t.Fatalf("run() = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "::error::cosign-wiring:") || !strings.Contains(stderr.String(), "1 problem(s)") {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}
}
