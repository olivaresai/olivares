// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"fmt"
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

func newTestChecker(t *testing.T, root string) *checker {
	t.Helper()
	canon, err := canonical(root)
	if err != nil {
		t.Fatalf("canonical(%s): %v", root, err)
	}
	return &checker{root: canon, scanned: map[string]bool{}}
}

func TestRunValidRepo(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, ".github/actions/helper/action.yml", `name: helper
runs:
  using: composite
  steps:
    - shell: bash
      run: apt-get install -y jq && cosign verify-blob --signature foo.sig foo
`)
	writeFixture(t, root, ".github/workflows/reusable.yml", `name: reusable
jobs:
  local-install:
    steps:
      - uses: ./.github/actions/install-cosign
        with:
          cosign-release: '`+approvedCosign+`'
`)
	writeFixture(t, root, ".github/workflows/release.yml", fmt.Sprintf(`name: release
jobs:
  sign:
    steps:
      - uses: %s@%s
        with:
          cosign-release: '%s'
      - uses: ./.github/actions/helper
  slsa:
    uses: slsa-framework/slsa-github-generator/.github/workflows/generator_generic_slsa3.yml@v2.1.0
  local-call:
    uses: ./.github/workflows/reusable.yml
`, installerRepo, approvedActionSHA, approvedCosign))

	var stdout, stderr bytes.Buffer
	if code := run(root, &stdout, &stderr); code != 0 {
		t.Fatalf("run() = %d, want 0 (stderr=%s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "cosign-pins: OK (2 installer step(s)") {
		t.Fatalf("unexpected stdout: %s", stdout.String())
	}
}

func TestInstallerPinViolations(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantMsg string
	}{
		{
			name: "missing @ref",
			yaml: `jobs:
  j:
    steps:
      - uses: sigstore/cosign-installer
        with:
          cosign-release: '` + approvedCosign + `'
`,
			wantMsg: "has no @ref",
		},
		{
			name: "wrong action revision",
			yaml: `jobs:
  j:
    steps:
      - uses: sigstore/cosign-installer@v3.8.0
        with:
          cosign-release: '` + approvedCosign + `'
`,
			wantMsg: "installer pinned to revision v3.8.0",
		},
		{
			name: "missing with mapping",
			yaml: fmt.Sprintf(`jobs:
  j:
    steps:
      - uses: %s@%s
`, installerRepo, approvedActionSHA),
			wantMsg: "has no `with:` mapping",
		},
		{
			name: "missing cosign-release input",
			yaml: fmt.Sprintf(`jobs:
  j:
    steps:
      - uses: %s@%s
        with:
          install-dir: /tmp/bin
`, installerRepo, approvedActionSHA),
			wantMsg: "has no `cosign-release` input",
		},
		{
			name: "wrong cosign-release version",
			yaml: fmt.Sprintf(`jobs:
  j:
    steps:
      - uses: %s@%s
        with:
          cosign-release: 'v2.5.2'
`, installerRepo, approvedActionSHA),
			wantMsg: "`cosign-release` is \"v2.5.2\"",
		},
		{
			name: "non-scalar cosign-release",
			yaml: fmt.Sprintf(`jobs:
  j:
    steps:
      - uses: %s@%s
        with:
          cosign-release: ['%s']
`, installerRepo, approvedActionSHA, approvedCosign),
			wantMsg: "does not resolve to a plain scalar",
		},
		{
			name: "aliased installer without with",
			yaml: fmt.Sprintf(`jobs:
  j:
    steps:
      - uses: &inst %s@%s
        with:
          cosign-release: '%s'
      - uses: *inst
`, installerRepo, approvedActionSHA, approvedCosign),
			wantMsg: "has no `with:` mapping",
		},
		{
			name: "duplicate mapping key",
			yaml: fmt.Sprintf(`jobs:
  j:
    steps:
      - uses: %s@%s
        with:
          cosign-release: '%s'
          cosign-release: 'v2.5.2'
`, installerRepo, approvedActionSHA, approvedCosign),
			wantMsg: `duplicate mapping key "cosign-release"`,
		},
		{
			name: "installer referenced outside executable steps",
			yaml: fmt.Sprintf(`jobs:
  j:
    strategy:
      matrix:
        action: ["%s@%s"]
    steps:
      - run: echo hi
`, installerRepo, approvedActionSHA),
			wantMsg: "the cosign installer action referenced outside a reviewed step",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			wf := writeFixture(t, root, ".github/workflows/ci.yml", tc.yaml)
			c := newTestChecker(t, root)
			c.scanFile(wf)
			if len(c.findings) == 0 {
				t.Fatalf("expected finding containing %q, got none", tc.wantMsg)
			}
			matched := false
			for _, f := range c.findings {
				if strings.Contains(f.msg, tc.wantMsg) {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("findings %v do not contain %q", c.findings, tc.wantMsg)
			}
		})
	}
}

func TestAlternativeAcquisitionPaths(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantMsg string
	}{
		{
			name: "go install cosign",
			yaml: `jobs:
  j:
    steps:
      - run: go install github.com/sigstore/cosign/v2/cmd/cosign@latest
`,
			wantMsg: "`go install`/`go run` of cosign",
		},
		{
			name: "curl release asset",
			yaml: `jobs:
  j:
    steps:
      - run: curl -sSL https://github.com/sigstore/cosign/releases/download/v2.6.4/cosign-linux-amd64 -o cosign
`,
			wantMsg: "a download of a cosign release asset",
		},
		{
			name: "gh release download",
			yaml: `jobs:
  j:
    steps:
      - run: gh release download v2.6.4 --pattern 'cosign*'
`,
			wantMsg: "a `gh release download` of cosign",
		},
		{
			name: "git clone cosign",
			yaml: `jobs:
  j:
    steps:
      - run: git clone https://github.com/sigstore/cosign
`,
			wantMsg: "a clone of the cosign source",
		},
		{
			name: "apt-get install cosign",
			yaml: `jobs:
  j:
    steps:
      - run: apt-get install -y cosign
`,
			wantMsg: "a package-manager installation of cosign",
		},
		{
			name: "pip install cosign",
			yaml: `jobs:
  j:
    steps:
      - run: pip3 install cosign
`,
			wantMsg: "a pip installation of cosign",
		},
		{
			name: "docker step image with cosign",
			yaml: `jobs:
  j:
    steps:
      - uses: docker://gcr.io/projectsigstore/cosign:v2.6.4
`,
			wantMsg: "supplies cosign outside the reviewed installer",
		},
		{
			name: "dynamic docker step image",
			yaml: `jobs:
  j:
    steps:
      - uses: docker://${{ matrix.image }}
`,
			wantMsg: "built from an expression",
		},
		{
			name: "job container with cosign image",
			yaml: `jobs:
  j:
    container:
      image: gcr.io/projectsigstore/cosign:v2.6.4
    steps:
      - run: echo ok
`,
			wantMsg: "job container uses image",
		},
		{
			name: "service container with dynamic expression",
			yaml: `jobs:
  j:
    services:
      helper:
        image: ${{ matrix.svc }}
    steps:
      - run: echo ok
`,
			wantMsg: "service container image",
		},
		{
			name: "matrix value naming cosign image",
			yaml: `jobs:
  j:
    strategy:
      matrix:
        img: ["ghcr.io/sigstore/cosign:v2.6.4"]
    steps:
      - run: echo ok
`,
			wantMsg: "names a cosign image",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			wf := writeFixture(t, root, ".github/workflows/ci.yml", tc.yaml)
			c := newTestChecker(t, root)
			c.scanFile(wf)
			if len(c.findings) == 0 {
				t.Fatalf("expected finding containing %q, got none", tc.wantMsg)
			}
			matched := false
			for _, f := range c.findings {
				if strings.Contains(f.msg, tc.wantMsg) {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("findings %v do not contain %q", c.findings, tc.wantMsg)
			}
		})
	}
}

func TestLocalActionsAndReusableWorkflows(t *testing.T) {
	t.Run("local action escapes repo root", func(t *testing.T) {
		root := t.TempDir()
		wf := writeFixture(t, root, ".github/workflows/ci.yml", `jobs:
  j:
    steps:
      - uses: ../outside-action
`)
		c := newTestChecker(t, root)
		c.scanFile(wf)
		if len(c.findings) == 0 || !strings.Contains(c.findings[0].msg, "OUTSIDE the repository root") {
			t.Fatalf("expected containment finding, got %v", c.findings)
		}
	})

	t.Run("local action missing action.yml", func(t *testing.T) {
		root := t.TempDir()
		wf := writeFixture(t, root, ".github/workflows/ci.yml", `jobs:
  j:
    steps:
      - uses: ./.github/actions/missing
`)
		c := newTestChecker(t, root)
		c.scanFile(wf)
		if len(c.findings) == 0 || !strings.Contains(c.findings[0].msg, "has no action.yml/action.yaml") {
			t.Fatalf("expected missing action metadata finding, got %v", c.findings)
		}
	})

	t.Run("local docker and node actions refused", func(t *testing.T) {
		root := t.TempDir()
		writeFixture(t, root, ".github/actions/dock/action.yml", `name: dock
runs:
  using: docker
  image: Dockerfile
`)
		writeFixture(t, root, ".github/actions/js/action.yml", `name: js
runs:
  using: node20
  main: index.js
`)
		wf := writeFixture(t, root, ".github/workflows/ci.yml", `jobs:
  j:
    steps:
      - uses: ./.github/actions/dock
      - uses: ./.github/actions/js
`)
		c := newTestChecker(t, root)
		c.scanFile(wf)
		if len(c.findings) != 2 {
			t.Fatalf("expected 2 findings (docker + node20), got %v", c.findings)
		}
	})

	t.Run("unapproved external and missing local reusable workflows", func(t *testing.T) {
		root := t.TempDir()
		wf := writeFixture(t, root, ".github/workflows/ci.yml", `jobs:
  ext:
    uses: other-org/other-repo/.github/workflows/ci.yml@v1
  loc:
    uses: ./.github/workflows/does-not-exist.yml
`)
		c := newTestChecker(t, root)
		c.scanFile(wf)
		if len(c.findings) != 2 {
			t.Fatalf("expected 2 findings, got %v", c.findings)
		}
	})

	t.Run("symlink escaping repository root is refused", func(t *testing.T) {
		outside := t.TempDir()
		outsideFile := writeFixture(t, outside, "evil.yml", "jobs: {}\n")
		root := t.TempDir()
		wfDir := filepath.Join(root, ".github", "workflows")
		if err := os.MkdirAll(wfDir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		link := filepath.Join(wfDir, "link.yml")
		if err := os.Symlink(outsideFile, link); err != nil {
			t.Skipf("symlink unsupported: %v", err)
		}
		c := newTestChecker(t, root)
		c.scanFile(link)
		if len(c.findings) == 0 || !strings.Contains(c.findings[0].msg, "OUTSIDE the repository root") {
			t.Fatalf("expected outside-root finding for symlink, got %v", c.findings)
		}
	})
}

func TestMalformedYAMLAndDeref(t *testing.T) {
	root := t.TempDir()

	empty := writeFixture(t, root, ".github/workflows/empty.yml", "# comment only\n")
	c := newTestChecker(t, root)
	c.scanFile(empty)
	if len(c.findings) != 1 || !strings.Contains(c.findings[0].msg, "empty or comment-only YAML") {
		t.Fatalf("expected empty YAML finding, got %v", c.findings)
	}

	invalid := writeFixture(t, root, ".github/workflows/invalid.yml", "jobs:\n  bad: [\n")
	c = newTestChecker(t, root)
	c.scanFile(invalid)
	if len(c.findings) != 1 || !strings.Contains(c.findings[0].msg, "cannot parse as YAML") {
		t.Fatalf("expected parse error finding, got %v", c.findings)
	}

	multi := writeFixture(t, root, ".github/workflows/multi.yml", "jobs: {}\n---\njobs: {}\n")
	c = newTestChecker(t, root)
	c.scanFile(multi)
	if len(c.findings) != 1 || !strings.Contains(c.findings[0].msg, "multi-document YAML") {
		t.Fatalf("expected multi-document finding, got %v", c.findings)
	}

	seqRoot := writeFixture(t, root, ".github/workflows/seq.yml", "- item1\n- item2\n")
	c = newTestChecker(t, root)
	c.scanFile(seqRoot)
	if len(c.findings) != 1 || !strings.Contains(c.findings[0].msg, "document root is not a mapping") {
		t.Fatalf("expected non-mapping root finding, got %v", c.findings)
	}

	cyc := &yaml.Node{Kind: yaml.AliasNode}
	cyc.Alias = cyc
	if got := deref(cyc); got != nil {
		t.Fatalf("expected nil for alias cycle, got %v", got)
	}
}

func TestRunFailureExitCodes(t *testing.T) {
	var stdout, stderr bytes.Buffer

	emptyRoot := t.TempDir()
	if code := run(emptyRoot, &stdout, &stderr); code != 1 {
		t.Fatalf("empty root exit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "no workflow or action metadata found") {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	noInstallerRoot := t.TempDir()
	writeFixture(t, noInstallerRoot, ".github/workflows/ci.yml", `jobs:
  build:
    steps:
      - run: echo ok
`)
	if code := run(noInstallerRoot, &stdout, &stderr); code != 1 {
		t.Fatalf("no-installer exit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "no sigstore/cosign-installer step found") {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	badRoot := t.TempDir()
	writeFixture(t, badRoot, ".github/workflows/ci.yml", `jobs:
  build:
    steps:
      - uses: sigstore/cosign-installer@v3.0.0
`)
	if code := run(badRoot, &stdout, &stderr); code != 1 {
		t.Fatalf("bad pin exit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "1 problem(s)") {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}
}
