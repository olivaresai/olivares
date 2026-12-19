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

func p38ResetFindings(t *testing.T) {
	t.Helper()
	findings = nil
	t.Cleanup(func() { findings = nil })
}

func p38WriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestCheckGoReleaserValidAndViolationsP38(t *testing.T) {
	p38ResetFindings(t)
	validRoot := t.TempDir()
	p38WriteFile(t, filepath.Join(validRoot, ".goreleaser.yaml"), `
signs:
  - id: archive-sig
    cmd: bash
    args:
      - scripts/cosign-verified.sh
      - sign-blob
docker_signs:
  - id: image-sig
    cmd: bash
    args:
      - scripts/cosign-verified.sh
      - sign
`)
	checkGoReleaser(validRoot)
	if len(findings) != 0 {
		t.Fatalf("expected 0 findings for valid .goreleaser.yaml, got %+v", findings)
	}

	findings = nil
	badRoot := t.TempDir()
	p38WriteFile(t, filepath.Join(badRoot, ".goreleaser.yaml"), `
signs:
  - id: direct-cosign
    cmd: cosign
    args: ["sign-blob"]
  - id: empty-args
    cmd: bash
    args: []
  - id: wrong-launcher
    cmd: bash
    args: ["scripts/other.sh", "sign-blob"]
`)
	checkGoReleaser(badRoot)
	if len(findings) != 4 {
		t.Fatalf("expected 4 findings (3 sign issues + missing docker_signs), got %d: %+v", len(findings), findings)
	}
	joined := ""
	for _, f := range findings {
		joined += f.msg + "\n"
	}
	for _, want := range []string{"direct-cosign", "empty-args", "wrong-launcher", "docker_signs"} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected findings to mention %q, got:\n%s", want, joined)
		}
	}
}

func TestCheckWorkflowsValidAndBypassDetectionP38(t *testing.T) {
	p38ResetFindings(t)
	root := t.TempDir()
	p38WriteFile(t, filepath.Join(root, ".github", "workflows", "release.yml"), `
name: release
jobs:
  publish:
    steps:
      - name: Install cosign
        if: github.ref_type == 'tag'
        uses: sigstore/cosign-installer@v3
      - name: Verify cosign
        if: github.ref_type == 'tag'
        run: bash scripts/assert-cosign-binary.sh
      - name: Sign safely
        run: |
          # cosign sign --yes ignored-comment
          bash scripts/cosign-verified.sh sign-blob artifact.tar.gz
`)
	checked := checkWorkflows(root)
	if checked != 1 {
		t.Fatalf("checked = %d, want 1", checked)
	}
	if len(findings) != 0 {
		t.Fatalf("expected 0 findings for valid workflow, got %+v", findings)
	}

	findings = nil
	bypassRoot := t.TempDir()
	p38WriteFile(t, filepath.Join(bypassRoot, ".github", "workflows", "bypass.yaml"), `
name: bypass
jobs:
  bad:
    steps:
      - name: Direct bypasses
        run: |
          # cosign sign --yes comment-only
          cosign sign --yes registry.example/img:latest
          "$OLIVARES_COSIGN_BIN" attest-blob --yes artifact.tar.gz
`)
	checked = checkWorkflows(bypassRoot)
	if checked != 1 {
		t.Fatalf("checked = %d, want 1", checked)
	}
	if len(findings) != 2 {
		t.Fatalf("expected 2 bypass findings, got %d: %+v", len(findings), findings)
	}
}

func TestCheckJobInstallerAssertionConditionMatchingP38(t *testing.T) {
	p38ResetFindings(t)
	root := t.TempDir()
	p38WriteFile(t, filepath.Join(root, ".github", "workflows", "cond.yml"), `
jobs:
  no-assert:
    steps:
      - uses: ./.github/actions/install-cosign
      - run: echo done
  cond-mismatch:
    steps:
      - if: startsWith(github.ref, 'refs/tags/v')
        uses: sigstore/cosign-installer@v3
      - run: bash scripts/assert-cosign-binary.sh
  uncond-installer-cond-assert:
    steps:
      - uses: sigstore/cosign-installer@v3
      - if: github.event_name == 'release'
        run: bash scripts/assert-cosign-binary.sh
`)
	checked := checkWorkflows(root)
	if checked != 1 {
		t.Fatalf("checked = %d, want 1", checked)
	}
	if len(findings) != 3 {
		t.Fatalf("expected 3 installer/assertion findings, got %d: %+v", len(findings), findings)
	}
	joined := ""
	for _, f := range findings {
		joined += f.msg + "\n"
	}
	for _, want := range []string{assertScript, "startsWith(github.ref", "no condition"} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected findings to mention %q, got:\n%s", want, joined)
		}
	}
}

func TestCheckWorkflowsMissingDirAndInvalidYAMLNonYAMLIgnoredP38(t *testing.T) {
	p38ResetFindings(t)
	emptyRoot := t.TempDir()
	if got := checkWorkflows(emptyRoot); got != 0 {
		t.Fatalf("checkWorkflows(missing) = %d, want 0", got)
	}
	if len(findings) != 1 || !strings.Contains(findings[0].msg, "no workflows directory") {
		t.Fatalf("expected missing workflows directory finding, got %+v", findings)
	}

	findings = nil
	mixedRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(mixedRoot, ".github", "workflows", "subdir"), 0o755); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}
	p38WriteFile(t, filepath.Join(mixedRoot, ".github", "workflows", "notes.txt"), "not yaml")
	p38WriteFile(t, filepath.Join(mixedRoot, ".github", "workflows", "broken.yml"), ":\n  - [unclosed")

	if got := checkWorkflows(mixedRoot); got != 0 {
		t.Fatalf("checkWorkflows(mixed) = %d, want 0", got)
	}
	if len(findings) != 1 || !strings.Contains(findings[0].msg, "cannot read or parse") {
		t.Fatalf("expected 1 parse finding, got %+v", findings)
	}
}

func TestDecodeOneDerefAndMapValueP38(t *testing.T) {
	dir := t.TempDir()

	emptyPath := filepath.Join(dir, "empty.yaml")
	p38WriteFile(t, emptyPath, "")
	if _, err := decodeOne(emptyPath); err == nil || !strings.Contains(err.Error(), "empty document") {
		t.Fatalf("decodeOne(empty) err = %v, want empty document", err)
	}

	seqPath := filepath.Join(dir, "seq.yaml")
	p38WriteFile(t, seqPath, "- one\n- two\n")
	if _, err := decodeOne(seqPath); err == nil || !strings.Contains(err.Error(), "not a mapping") {
		t.Fatalf("decodeOne(seq) err = %v, want not a mapping", err)
	}

	aliasPath := filepath.Join(dir, "alias.yaml")
	p38WriteFile(t, aliasPath, "base: &def\n  target: ok\nref: *def\n")
	doc, err := decodeOne(aliasPath)
	if err != nil {
		t.Fatalf("decodeOne(alias) error: %v", err)
	}
	ref := mapValue(doc, "ref")
	if ref == nil {
		t.Fatalf("mapValue(doc, \"ref\") = nil")
	}
	target := mapValue(ref, "target")
	if target == nil || target.Value != "ok" {
		t.Fatalf("resolved alias target = %+v, want \"ok\"", target)
	}
	if mapValue(doc, "missing") != nil {
		t.Fatalf("expected nil for missing key")
	}

	// Cyclic alias must terminate safely via depth guard.
	a := &yaml.Node{Kind: yaml.AliasNode}
	b := &yaml.Node{Kind: yaml.AliasNode, Alias: a}
	a.Alias = b
	if deref(a) != nil {
		t.Fatalf("expected nil from cyclic alias deref")
	}
}
