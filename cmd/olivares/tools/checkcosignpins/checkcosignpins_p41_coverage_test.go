// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func p41NewChecker(t *testing.T) (*checker, string) {
	t.Helper()
	root := t.TempDir()
	canon, err := canonical(root)
	if err != nil {
		t.Fatalf("canonical(%q): %v", root, err)
	}
	return &checker{root: canon, scanned: map[string]bool{}}, canon
}

func p41WriteFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func TestCheckerValidPinnedWorkflowAndLocalInstallerP41(t *testing.T) {
	c, root := p41NewChecker(t)
	wf := p41WriteFile(t, root, ".github/workflows/release.yml", `
name: release
jobs:
  sign:
    runs-on: ubuntu-latest
    steps:
      - uses: `+installerRepo+`@`+approvedActionSHA+`
        with:
          cosign-release: '`+approvedCosign+`'
      - uses: ./.github/actions/install-cosign
        with:
          cosign-release: '`+approvedCosign+`'
      - run: apt-get install -y jq && cosign verify-blob artifact.tar.gz
`)
	p41WriteFile(t, root, ".github/actions/sample/action.yaml", `
name: sample
runs:
  using: composite
  steps:
    - run: echo ok
      shell: bash
`)

	files, err := c.collect()
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("collect found %d files, want 2: %v", len(files), files)
	}
	for _, f := range files {
		c.scanFile(f)
	}
	// Scanning the same file again must be a no-op (cycle/duplicate guard).
	c.scanFile(wf)

	if len(c.findings) != 0 {
		t.Fatalf("unexpected findings: %+v", c.findings)
	}
	if c.installers != 2 {
		t.Fatalf("installers = %d, want 2", c.installers)
	}
	if len(c.scannedFiles) != 2 {
		t.Fatalf("scannedFiles = %d, want 2", len(c.scannedFiles))
	}
}

func TestCheckerRejectsUnpinnedAndMalformedInstallerStepsP41(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "missing_ref",
			yaml: "jobs:\n  j:\n    steps:\n      - uses: " + installerRepo + "\n",
			want: "has no @ref",
		},
		{
			name: "wrong_sha",
			yaml: "jobs:\n  j:\n    steps:\n      - uses: " + installerRepo + "@0000000000000000000000000000000000000000\n        with:\n          cosign-release: '" + approvedCosign + "'\n",
			want: "installer pinned to revision",
		},
		{
			name: "missing_with",
			yaml: "jobs:\n  j:\n    steps:\n      - uses: " + installerRepo + "@" + approvedActionSHA + "\n",
			want: "has no `with:` mapping",
		},
		{
			name: "missing_release_input",
			yaml: "jobs:\n  j:\n    steps:\n      - uses: " + installerRepo + "@" + approvedActionSHA + "\n        with:\n          install-dir: /tmp/bin\n",
			want: "has no `cosign-release` input",
		},
		{
			name: "wrong_release_version",
			yaml: "jobs:\n  j:\n    steps:\n      - uses: " + installerRepo + "@" + approvedActionSHA + "\n        with:\n          cosign-release: 'v2.5.0'\n",
			want: "`cosign-release` is",
		},
		{
			name: "non_scalar_uses",
			yaml: "jobs:\n  j:\n    steps:\n      - uses: [a, b]\n",
			want: "does not resolve to a plain scalar",
		},
	}

	for _, tc := range cases {
		c, root := p41NewChecker(t)
		f := p41WriteFile(t, root, ".github/workflows/"+tc.name+".yml", tc.yaml)
		c.scanFile(f)
		if len(c.findings) == 0 {
			t.Errorf("%s: expected finding containing %q, got none", tc.name, tc.want)
			continue
		}
		matched := false
		for _, fd := range c.findings {
			if strings.Contains(fd.msg, tc.want) {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("%s: findings %+v did not contain %q", tc.name, c.findings, tc.want)
		}
	}
}

func TestCheckerRejectsInvalidYAMLMultiDocDuplicateKeysAndAliasDepthP41(t *testing.T) {
	c, root := p41NewChecker(t)

	emptyFile := p41WriteFile(t, root, ".github/workflows/empty.yml", "# only comment\n")
	c.scanFile(emptyFile)

	multiDoc := p41WriteFile(t, root, ".github/workflows/multi.yml", "name: one\n---\nname: two\n")
	c.scanFile(multiDoc)

	seqRoot := p41WriteFile(t, root, ".github/workflows/seq.yml", "- item1\n- item2\n")
	c.scanFile(seqRoot)

	dupKey := p41WriteFile(t, root, ".github/workflows/dup.yml", "name: first\nname: second\n")
	c.scanFile(dupKey)

	if len(c.findings) < 4 {
		t.Fatalf("expected at least 4 findings across malformed inputs, got %d: %+v", len(c.findings), c.findings)
	}

	// Build a synthetic alias chain deeper than maxAliasDepth to verify deref terminates safely.
	leaf := &yaml.Node{Kind: yaml.ScalarNode, Value: "leaf"}
	cur := leaf
	for i := 0; i <= maxAliasDepth; i++ {
		cur = &yaml.Node{Kind: yaml.AliasNode, Alias: cur}
	}
	if got := deref(cur); got != nil {
		t.Errorf("deref over maxAliasDepth = %#v, want nil", got)
	}
}

func TestCheckerRejectsAcquisitionPathsContainersAndMatrixP41(t *testing.T) {
	c, root := p41NewChecker(t)
	wf := p41WriteFile(t, root, ".github/workflows/bad.yml", `
name: bad
jobs:
  build:
    container:
      image: gcr.io/projectsigstore/cosign:v2.6.4
    services:
      helper:
        image: ${{ matrix.img }}
    strategy:
      matrix:
        img:
          - ghcr.io/sigstore/cosign:v2.6.4
    steps:
      - uses: docker://ghcr.io/sigstore/cosign:v2.6.4
      - uses: docker://${{ inputs.img }}
      - run: go install github.com/sigstore/cosign/v2/cmd/cosign@latest
      - run: pip install cosign
`)
	c.scanFile(wf)
	if len(c.findings) < 6 {
		t.Fatalf("expected at least 6 findings for container/matrix/docker/run violations, got %d: %+v", len(c.findings), c.findings)
	}
}

func TestCheckerContainmentLocalActionsAndReusableWorkflowsP41(t *testing.T) {
	c, root := p41NewChecker(t)

	if _, err := c.contain(filepath.Join(root, "..", "outside.yml")); err == nil {
		t.Error("contain allowed parent-directory escape")
	}

	p41WriteFile(t, root, "local-docker/action.yml", "name: d\nruns:\n  using: docker\n  image: alpine:3.20\n")
	p41WriteFile(t, root, "local-node/action.yml", "name: n\nruns:\n  using: node20\n  main: index.js\n")

	wf := p41WriteFile(t, root, ".github/workflows/reuse.yml", `
name: reuse
jobs:
  ok_slsa:
    uses: slsa-framework/slsa-github-generator/.github/workflows/generator_generic_slsa3.yml@v2.1.0
  bad_ext:
    uses: untrusted/repo/.github/workflows/ci.yml@main
  missing_local:
    uses: ./.github/workflows/does-not-exist.yml
  local_steps:
    steps:
      - uses: ./local-docker
      - uses: ./local-node
      - uses: ../escaped-action
`)
	c.scanFile(wf)

	wantSubstrings := []string{
		"calls external reusable workflow",
		"does not exist",
		"Docker action",
		"JavaScript action",
		"OUTSIDE the repository root",
	}
	for _, want := range wantSubstrings {
		found := false
		for _, fd := range c.findings {
			if strings.Contains(fd.msg, want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected finding containing %q, got %+v", want, c.findings)
		}
	}
}
