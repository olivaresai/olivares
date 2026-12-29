// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package fscontent

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/sdk"
)

func TestNormalizeModeOrDefaultBoolOrSplitListP51(t *testing.T) {
	if got := normalizeMode("export"); got != modeExport {
		t.Fatalf("normalizeMode(export) = %q, want %q", got, modeExport)
	}
	if got := normalizeMode("  EXPORT "); got != modeExport {
		t.Fatalf("normalizeMode(EXPORT) = %q, want %q", got, modeExport)
	}
	if got := normalizeMode(""); got != modeLive {
		t.Fatalf("normalizeMode(empty) = %q, want %q", got, modeLive)
	}
	if got := normalizeMode("other"); got != modeLive {
		t.Fatalf("normalizeMode(other) = %q, want %q", got, modeLive)
	}

	if got := orDefault("", "fallback"); got != "fallback" {
		t.Fatalf("orDefault(empty) = %q, want fallback", got)
	}
	if got := orDefault("custom", "fallback"); got != "custom" {
		t.Fatalf("orDefault(custom) = %q, want custom", got)
	}

	if got := boolOr("", true); !got {
		t.Fatal("boolOr(empty, true) should return true")
	}
	if got := boolOr("false", true); got {
		t.Fatal("boolOr(false, true) should return false")
	}
	if got := boolOr("notabool", true); !got {
		t.Fatal("boolOr(invalid, true) should fall back to default true")
	}
	if got := boolOr("notabool", false); got {
		t.Fatal("boolOr(invalid, false) should fall back to default false")
	}

	if got := splitList(""); got != nil {
		t.Fatalf("splitList(empty) = %#v, want nil", got)
	}
	if got := splitList(" *.md , , docs/*.txt "); !reflect.DeepEqual(got, []string{"*.md", "docs/*.txt"}) {
		t.Fatalf("splitList = %#v, want [*.md docs/*.txt]", got)
	}
}

func TestParseIntAndInt64DefaultP51(t *testing.T) {
	if got, err := parseIntDefault("", 42); err != nil || got != 42 {
		t.Fatalf("parseIntDefault(empty) = (%d, %v), want (42, nil)", got, err)
	}
	if got, err := parseIntDefault("128", 42); err != nil || got != 128 {
		t.Fatalf("parseIntDefault(128) = (%d, %v), want (128, nil)", got, err)
	}
	for _, bad := range []string{"0", "-5", "abc"} {
		if _, err := parseIntDefault(bad, 42); err == nil {
			t.Errorf("parseIntDefault(%q) expected error, got nil", bad)
		}
	}

	if got, err := parseInt64Default("", 1024); err != nil || got != 1024 {
		t.Fatalf("parseInt64Default(empty) = (%d, %v), want (1024, nil)", got, err)
	}
	if got, err := parseInt64Default("4096", 1024); err != nil || got != 4096 {
		t.Fatalf("parseInt64Default(4096) = (%d, %v), want (4096, nil)", got, err)
	}
	for _, bad := range []string{"0", "-10", "xyz"} {
		if _, err := parseInt64Default(bad, 1024); err == nil {
			t.Errorf("parseInt64Default(%q) expected error, got nil", bad)
		}
	}
}

func TestParseConfigCapsAndValidationP51(t *testing.T) {
	sc, err := parseConfig(sdk.Config{Settings: map[string]string{
		fMode:          "EXPORT",
		fRoot:          "/srv/docs",
		fMaxFileBytes:  strconv.Itoa(content.MaxBodyBytes + 9999),
		fMaxFiles:      strconv.Itoa(maxFilesCeiling + 50),
		fMaxTotalBytes: "2048",
		fTextOnly:      "false",
		fMapPOSIXACL:   "false",
	}})
	if err != nil {
		t.Fatalf("parseConfig error = %v", err)
	}
	if sc.mode != modeExport {
		t.Fatalf("mode = %q, want %q", sc.mode, modeExport)
	}
	if sc.maxFileBytes != content.MaxBodyBytes {
		t.Fatalf("maxFileBytes = %d, want capped %d", sc.maxFileBytes, content.MaxBodyBytes)
	}
	if sc.maxFiles != maxFilesCeiling {
		t.Fatalf("maxFiles = %d, want capped %d", sc.maxFiles, maxFilesCeiling)
	}
	if sc.maxTotalBytes != 2048 || sc.textOnly || sc.mapPOSIXACL {
		t.Fatalf("unexpected parsed fields: %+v", sc)
	}
	if got := sc.container(); got != "file:/srv/docs" {
		t.Fatalf("container() = %q, want file:/srv/docs", got)
	}
	sc.spaceRef = "space:finance"
	if got := sc.container(); got != "space:finance" {
		t.Fatalf("container() with spaceRef = %q, want space:finance", got)
	}

	if _, err := parseConfig(sdk.Config{Settings: map[string]string{fMaxFileBytes: "-1"}}); err == nil {
		t.Fatal("expected error for negative max_file_bytes")
	}
	if _, err := parseConfig(sdk.Config{Settings: map[string]string{fMaxFiles: "bad"}}); err == nil {
		t.Fatal("expected error for invalid max_files")
	}
	if _, err := parseConfig(sdk.Config{Settings: map[string]string{fMaxTotalBytes: "0"}}); err == nil {
		t.Fatal("expected error for zero max_total_bytes")
	}
	if _, err := parseConfig(sdk.Config{Settings: map[string]string{fInclude: "[unclosed"}}); err == nil {
		t.Fatal("expected error for invalid include glob")
	}
}

func TestAssembleDocumentP51(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "policy.md")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	sc := &sourceConfig{
		root:            dir,
		classifyDefault: "internal",
		classXattr:      defaultClassXattr,
		labelsXattr:     defaultLabelsXattr,
		userPrefix:      defaultUserPrefix,
		groupPrefix:     defaultGroupPrefix,
	}
	fe := fileEntry{
		rel:         "policy.md",
		title:       "policy.md",
		contentType: "text/markdown",
		modTime:     time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC),
		size:        5,
	}
	doc, err := assembleDocument(f, sc, fe, "hello", "text/plain", true, map[string]string{
		"extracted":           "true",
		"source_content_type": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	})
	if err != nil || doc.Source != SourceFilesystem || doc.DocID != "policy.md" || doc.ContentType != "text/plain" {
		t.Fatalf("unexpected assembled doc header: %+v, %v", doc, err)
	}
	if doc.Classification != "internal" {
		t.Fatalf("classification = %q, want internal", doc.Classification)
	}
	if doc.Attributes["path"] != "policy.md" || doc.Attributes["truncated"] != "true" || doc.Attributes["extracted"] != "true" {
		t.Fatalf("unexpected attributes: %#v", doc.Attributes)
	}
}
