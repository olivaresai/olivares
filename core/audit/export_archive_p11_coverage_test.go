// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package audit

import (
	"strings"
	"testing"
)

func TestAuditExportFormatRegistryP11(t *testing.T) {
	formats := Formats()
	if len(formats) == 0 {
		t.Fatalf("Formats() returned empty slice")
	}

	expectedPush := []Format{
		FormatCEF,
		FormatLEEF,
		FormatSyslog,
		FormatOTLP,
		FormatOTLPEnvelope,
		FormatOTLPLogRecord,
		FormatOCSF,
	}
	for _, f := range expectedPush {
		if !ValidFormat(f) {
			t.Errorf("ValidFormat(%q) = false, want true", f)
		}
	}

	// Pull-only file formats and unknown spellings are not valid push formats.
	for _, bad := range []Format{FormatCSV, FormatJSON, "", Format("unknown"), Format("CEF")} {
		if ValidFormat(bad) {
			t.Errorf("ValidFormat(%q) = true, want false", bad)
		}
	}

	def := DefaultFormat()
	if !ValidFormat(def) {
		t.Fatalf("DefaultFormat() = %q is not valid", def)
	}

	list := FormatList()
	parts := strings.Split(list, "|")
	if len(parts) != len(formats) {
		t.Fatalf("FormatList() = %q has %d parts, want %d", list, len(parts), len(formats))
	}
	for i, f := range formats {
		if parts[i] != string(f) {
			t.Errorf("FormatList()[%d] = %q, want %q", i, parts[i], f)
		}
	}
}

func TestAuditPullExportFormatRegistryP11(t *testing.T) {
	pull := PullFormats()
	push := Formats()
	if len(pull) <= len(push) {
		t.Fatalf("PullFormats() len %d should exceed Formats() len %d", len(pull), len(push))
	}

	for _, f := range append(push, FormatCSV, FormatJSON) {
		if !ValidPullFormat(f) {
			t.Errorf("ValidPullFormat(%q) = false, want true", f)
		}
	}
	for _, bad := range []Format{"", Format("xml"), Format("CSV")} {
		if ValidPullFormat(bad) {
			t.Errorf("ValidPullFormat(%q) = true, want false", bad)
		}
	}

	list := PullFormatList()
	parts := strings.Split(list, "|")
	if len(parts) != len(pull) {
		t.Fatalf("PullFormatList() = %q has %d parts, want %d", list, len(parts), len(pull))
	}
	for i, f := range pull {
		if parts[i] != string(f) {
			t.Errorf("PullFormatList()[%d] = %q, want %q", i, parts[i], f)
		}
	}
}

func TestAuditArchiveSegmentKeysAndConstantsP11(t *testing.T) {
	if ArchiveFormat != "olivares.audit.archive.v2" {
		t.Fatalf("ArchiveFormat = %q", ArchiveFormat)
	}
	if ArchiveFormatV1 != "olivares.audit.archive.v1" {
		t.Fatalf("ArchiveFormatV1 = %q", ArchiveFormatV1)
	}
	if len(ArchiveFormats) < 2 || ArchiveFormats[0] != ArchiveFormat || ArchiveFormats[1] != ArchiveFormatV1 {
		t.Fatalf("ArchiveFormats = %v, want newest first [v2, v1]", ArchiveFormats)
	}
	if ActionArchiveSegment != "audit.archive.segment" || ActionGap != "audit.gap" {
		t.Fatalf("unexpected archive action constants: %q, %q", ActionArchiveSegment, ActionGap)
	}
	if DefaultSegmentEvents <= 0 {
		t.Fatalf("DefaultSegmentEvents = %d, want > 0", DefaultSegmentEvents)
	}

	k1 := SegmentKey("tenant-a", 1, 100)
	if k1 != "tenant-a/seg-000000000001-000000000100.jsonl" {
		t.Fatalf("SegmentKey(1, 100) = %q", k1)
	}
	k2 := SegmentKey("tenant-a", 101, 10000)
	if k1 >= k2 {
		t.Fatalf("expected lexicographic order: %q < %q", k1, k2)
	}

	mk := SegmentManifestKey("tenant-a", 1, 100)
	if mk != k1+".manifest.json" {
		t.Fatalf("SegmentManifestKey = %q, want %q", mk, k1+".manifest.json")
	}
}
