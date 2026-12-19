// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package airgap

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func sampleValidManifestJSON() string {
	return `{
		"schema": "olivares.airgap.kit.v1",
		"schema_version": 1,
		"kit_id": "kit-test-001",
		"version": "1.1.0",
		"min_version": "1.0.0",
		"channel": "stable",
		"edition": "enterprise",
		"set_slug": "ent",
		"created_at": "2026-12-15T12:00:00Z",
		"expires_at": "2027-03-15T12:00:00Z",
		"trust_roots": {
			"ota_key_fingerprint": "a1b2c3d4"
		},
		"checksums_file": {
			"path": "checksums.sha256",
			"sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			"sig_path": "checksums.sha256.sig"
		}
	}`
}

func TestParseManifestValid(t *testing.T) {
	m, err := ParseManifest([]byte(sampleValidManifestJSON()))
	if err != nil {
		t.Fatalf("ParseManifest valid: %v", err)
	}
	if m.Version != "1.1.0" || m.Edition != "enterprise" || m.Channel != "stable" {
		t.Fatalf("unexpected parsed fields: %+v", m)
	}
	if m.Expired(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("expected manifest not expired before expires_at")
	}
	if !m.Expired(time.Date(2027, 3, 15, 12, 0, 0, 0, time.UTC)) {
		t.Fatal("expected manifest expired at expires_at")
	}
}

func TestParseManifestRejectsUnknownFields(t *testing.T) {
	bad := strings.Replace(sampleValidManifestJSON(), `"set_slug": "ent",`, `"set_slug": "ent", "unknown_field": true,`, 1)
	if _, err := ParseManifest([]byte(bad)); err == nil {
		t.Fatal("expected DisallowUnknownFields error, got nil")
	}
}

func TestParseManifestRejectsTrailingData(t *testing.T) {
	bad := sampleValidManifestJSON() + ` {"extra": 1}`
	if _, err := ParseManifest([]byte(bad)); err == nil {
		t.Fatal("expected trailing data error, got nil")
	}
}

func TestParseManifestRejectsMissingExpiry(t *testing.T) {
	bad := strings.Replace(sampleValidManifestJSON(), `"expires_at": "2027-03-15T12:00:00Z",`, "", 1)
	if _, err := ParseManifest([]byte(bad)); err == nil {
		t.Fatal("expected missing expires_at error, got nil")
	}
}

func TestSafeRelPath(t *testing.T) {
	okCases := []string{
		"checksums.sha256",
		"ota/manifest.json",
		"packages/rpm/olivares-server-1.1.0-1.x86_64.rpm",
	}
	for _, p := range okCases {
		if _, err := SafeRelPath(p); err != nil {
			t.Errorf("SafeRelPath(%q) unexpected error: %v", p, err)
		}
	}

	badCases := []string{
		"",
		".",
		"..",
		"../etc/passwd",
		"ota/../../etc/passwd",
		"/etc/passwd",
		`ota\manifest.json`,
		"ota/bad\x00name",
	}
	for _, p := range badCases {
		if _, err := SafeRelPath(p); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("SafeRelPath(%q) = %v, want ErrUnsafePath", p, err)
		}
	}
}

func TestParseToolsIndex(t *testing.T) {
	valid := `{
		"schema": "olivares.airgap.tools-index.v1",
		"schema_version": 1,
		"generated_at": "2026-12-15T12:00:00Z",
		"tools": [
			{
				"tool_id": "claude",
				"version": "1.2.3",
				"os": "linux",
				"arch": "amd64",
				"path": "claude/1.2.3/claude_1.2.3_linux_amd64.tar.gz",
				"sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
				"size_bytes": 1024,
				"binary_relpath": "bin/claude",
				"license_spdx": "Proprietary"
			}
		]
	}`
	idx, err := ParseToolsIndex([]byte(valid))
	if err != nil {
		t.Fatalf("ParseToolsIndex valid: %v", err)
	}
	if idx.SchemaVersion != ToolsIndexSchemaVersion || len(idx.Tools) != 1 || idx.Tools[0].ToolID != "claude" {
		t.Fatalf("unexpected tools index: %+v", idx)
	}

	badVersion := strings.Replace(valid, `"schema_version": 1,`, `"schema_version": 2,`, 1)
	if _, err := ParseToolsIndex([]byte(badVersion)); err == nil {
		t.Fatal("expected unsupported schema_version error in tools index, got nil")
	}

	badUnknown := strings.Replace(valid, `"license_spdx": "Proprietary"`, `"extra": 1`, 1)
	if _, err := ParseToolsIndex([]byte(badUnknown)); err == nil {
		t.Fatal("expected unknown field error in tools index, got nil")
	}
}
