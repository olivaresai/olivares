// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func buildPlaceV2TestTarGz(t *testing.T, entries []struct {
	name     string
	typeflag byte
	body     string
	linkname string
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: e.typeflag,
			Mode:     0o644,
			Linkname: e.linkname,
		}
		if e.typeflag == tar.TypeDir {
			hdr.Mode = 0o755
		}
		if e.typeflag == tar.TypeReg {
			hdr.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar WriteHeader(%s): %v", e.name, err)
		}
		if e.typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatalf("tar Write(%s): %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar Close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip Close: %v", err)
	}
	return buf.Bytes()
}

func TestPlaceV2CopyPlacedFileCoverage(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "src.bin"), []byte("payload-bytes"), 0o600); err != nil {
		t.Fatalf("write src: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "existing.bin"), []byte("old"), 0o600); err != nil {
		t.Fatalf("write existing: %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer func() { _ = root.Close() }()

	tests := []struct {
		name     string
		srcRel   string
		dstRel   string
		perm     os.FileMode
		wantKind string
	}{
		{
			name:   "copies file with requested mode",
			srcRel: "src.bin",
			dstRel: "dst.bin",
			perm:   0o755,
		},
		{
			name:     "missing source refused",
			srcRel:   "missing.bin",
			dstRel:   "dst2.bin",
			perm:     0o644,
			wantKind: KindDestinationNotWritable,
		},
		{
			name:     "existing destination refused by O_EXCL",
			srcRel:   "src.bin",
			dstRel:   "existing.bin",
			perm:     0o644,
			wantKind: KindDestinationNotWritable,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := copyPlacedFile(root, tc.srcRel, tc.dstRel, tc.perm)
			if tc.wantKind != "" {
				if KindOf(err) != tc.wantKind {
					t.Fatalf("KindOf(%v) = %q, want %q", err, KindOf(err), tc.wantKind)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			got, err := os.ReadFile(filepath.Join(dir, tc.dstRel))
			if err != nil {
				t.Fatalf("read dst: %v", err)
			}
			if string(got) != "payload-bytes" {
				t.Errorf("dst content = %q, want %q", string(got), "payload-bytes")
			}
			fi, err := os.Stat(filepath.Join(dir, tc.dstRel))
			if err != nil {
				t.Fatalf("stat dst: %v", err)
			}
			if fi.Mode().Perm() != tc.perm {
				t.Errorf("dst mode = %o, want %o", fi.Mode().Perm(), tc.perm)
			}
		})
	}
}

func TestPlaceV2InventoryLayoutCoverage(t *testing.T) {
	dir := t.TempDir()
	prefix := "stage"
	if err := os.MkdirAll(filepath.Join(dir, prefix, "bin"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	content := []byte("hello-tool")
	if err := os.WriteFile(filepath.Join(dir, prefix, "bin", "tool"), content, 0o644); err != nil {
		t.Fatalf("write tool: %v", err)
	}
	if err := os.Symlink("bin/tool", filepath.Join(dir, prefix, "link")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	wantSum := sha256.Sum256(content)
	wantHex := hex.EncodeToString(wantSum[:])

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer func() { _ = root.Close() }()

	tests := []struct {
		name     string
		layout   ExpectedLayout
		wantKind string
	}{
		{
			name: "valid directory and regular file",
			layout: ExpectedLayout{
				Members: []ExpectedMember{
					{Path: "bin", Kind: MemberKindDirectory, FinalMode: 0o755},
					{Path: "bin/tool", Kind: MemberKindRegular, FinalMode: 0o755},
				},
			},
		},
		{
			name: "missing member refused as damaged",
			layout: ExpectedLayout{
				Members: []ExpectedMember{{Path: "bin/absent", Kind: MemberKindRegular}},
			},
			wantKind: KindDamaged,
		},
		{
			name: "symlink member refused as damaged",
			layout: ExpectedLayout{
				Members: []ExpectedMember{{Path: "link", Kind: MemberKindRegular}},
			},
			wantKind: KindDamaged,
		},
		{
			name: "regular file where directory expected refused",
			layout: ExpectedLayout{
				Members: []ExpectedMember{{Path: "bin/tool", Kind: MemberKindDirectory}},
			},
			wantKind: KindDamaged,
		},
		{
			name: "directory where regular file expected refused",
			layout: ExpectedLayout{
				Members: []ExpectedMember{{Path: "bin", Kind: MemberKindRegular}},
			},
			wantKind: KindDamaged,
		},
		{
			name: "unknown member kind refused",
			layout: ExpectedLayout{
				Members: []ExpectedMember{{Path: "bin", Kind: "fifo"}},
			},
			wantKind: KindDamaged,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inv, err := inventoryLayout(root, prefix, tc.layout)
			if tc.wantKind != "" {
				if KindOf(err) != tc.wantKind {
					t.Fatalf("KindOf(%v) = %q, want %q", err, KindOf(err), tc.wantKind)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(inv.Members) != 2 {
				t.Fatalf("len(Members) = %d, want 2", len(inv.Members))
			}
			if inv.Members[0].Kind != MemberKindDirectory || inv.Members[0].SHA256 != "" || inv.Members[0].Size != 0 {
				t.Errorf("unexpected dir member: %+v", inv.Members[0])
			}
			if inv.Members[1].Kind != MemberKindRegular || inv.Members[1].SHA256 != wantHex || inv.Members[1].Size != int64(len(content)) {
				t.Errorf("unexpected regular member: %+v", inv.Members[1])
			}
		})
	}
}

func TestPlaceV2ExtractTarGzCoverage(t *testing.T) {
	baseLayout := ExpectedLayout{
		Members: []ExpectedMember{
			{Path: "bin", Kind: MemberKindDirectory, FinalMode: 0o755},
			{Path: "bin/app", Kind: MemberKindRegular, FinalMode: 0o755},
		},
		Limits: ExtractionLimits{
			MaxMemberBytes:   16,
			MaxExpandedBytes: 20,
		},
	}

	tests := []struct {
		name     string
		archive  []byte
		layout   ExpectedLayout
		cancel   bool
		wantKind string
		wantErr  error
	}{
		{
			name: "valid archive extracts regular file and creates missing layout dir",
			archive: buildPlaceV2TestTarGz(t, []struct {
				name     string
				typeflag byte
				body     string
				linkname string
			}{
				{name: "./bin/app", typeflag: tar.TypeReg, body: "ok-bytes"},
			}),
			layout: baseLayout,
		},
		{
			name:     "non-gzip archive rejected",
			archive:  []byte("not-a-gzip"),
			layout:   baseLayout,
			wantKind: KindManifestInvalid,
		},
		{
			name: "path traversal rejected",
			archive: buildPlaceV2TestTarGz(t, []struct {
				name     string
				typeflag byte
				body     string
				linkname string
			}{
				{name: "../escape", typeflag: tar.TypeReg, body: "x"},
			}),
			layout:   baseLayout,
			wantKind: KindManifestInvalid,
		},
		{
			name: "unlisted member rejected",
			archive: buildPlaceV2TestTarGz(t, []struct {
				name     string
				typeflag byte
				body     string
				linkname string
			}{
				{name: "bin/extra", typeflag: tar.TypeReg, body: "x"},
			}),
			layout:   baseLayout,
			wantKind: KindManifestInvalid,
		},
		{
			name: "duplicate member rejected",
			archive: buildPlaceV2TestTarGz(t, []struct {
				name     string
				typeflag byte
				body     string
				linkname string
			}{
				{name: "bin/app", typeflag: tar.TypeReg, body: "a"},
				{name: "bin/app", typeflag: tar.TypeReg, body: "b"},
			}),
			layout:   baseLayout,
			wantKind: KindManifestInvalid,
		},
		{
			name: "symlink tar entry rejected",
			archive: buildPlaceV2TestTarGz(t, []struct {
				name     string
				typeflag byte
				body     string
				linkname string
			}{
				{name: "bin/app", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"},
			}),
			layout:   baseLayout,
			wantKind: KindManifestInvalid,
		},
		{
			name: "member exceeding max_member_bytes rejected",
			archive: buildPlaceV2TestTarGz(t, []struct {
				name     string
				typeflag byte
				body     string
				linkname string
			}{
				{name: "bin/app", typeflag: tar.TypeReg, body: "12345678901234567"},
			}),
			layout:   baseLayout,
			wantKind: KindResponseTooLarge,
		},
		{
			name: "missing required regular member rejected",
			archive: buildPlaceV2TestTarGz(t, []struct {
				name     string
				typeflag byte
				body     string
				linkname string
			}{
				{name: "bin", typeflag: tar.TypeDir},
			}),
			layout:   baseLayout,
			wantKind: KindManifestInvalid,
		},
		{
			name: "canceled context aborts extraction",
			archive: buildPlaceV2TestTarGz(t, []struct {
				name     string
				typeflag byte
				body     string
				linkname string
			}{
				{name: "bin/app", typeflag: tar.TypeReg, body: "ok"},
			}),
			layout:  baseLayout,
			cancel:  true,
			wantErr: context.Canceled,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "pkg.tgz"), tc.archive, 0o600); err != nil {
				t.Fatalf("write archive: %v", err)
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatalf("OpenRoot: %v", err)
			}
			defer func() { _ = root.Close() }()

			ctx := context.Background()
			if tc.cancel {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}

			err = extractTarGz(ctx, root, "out", "pkg.tgz", tc.layout)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if tc.wantKind != "" {
				if KindOf(err) != tc.wantKind {
					t.Fatalf("KindOf(%v) = %q, want %q", err, KindOf(err), tc.wantKind)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			got, err := os.ReadFile(filepath.Join(dir, "out", "bin", "app"))
			if err != nil {
				t.Fatalf("read extracted app: %v", err)
			}
			if string(got) != "ok-bytes" {
				t.Errorf("extracted content = %q, want %q", string(got), "ok-bytes")
			}
		})
	}
}

func TestPlaceV2ApplyFinalModesCoverage(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "rel", "bin"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rel", "bin", "app"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write app: %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer func() { _ = root.Close() }()

	layout := ExpectedLayout{
		Members: []ExpectedMember{
			{Path: "bin", Kind: MemberKindDirectory, FinalMode: 0o755},
			{Path: "bin/app", Kind: MemberKindRegular, FinalMode: 0o755},
		},
	}
	inv := &ObservedPayloadInventory{
		Members: []ObservedMember{
			{Path: "bin", Kind: MemberKindDirectory, Mode: 0o700},
			{Path: "bin/app", Kind: MemberKindRegular, Mode: 0o600},
		},
	}

	if err := applyFinalModes(root, "rel", layout, inv); err != nil {
		t.Fatalf("applyFinalModes() error = %v", err)
	}
	if inv.Members[0].Mode != 0o755 || inv.Members[1].Mode != 0o755 {
		t.Fatalf("inventory modes not updated: %+v", inv.Members)
	}

	missingLayout := ExpectedLayout{
		Members: []ExpectedMember{{Path: "bin/missing", Kind: MemberKindRegular, FinalMode: 0o755}},
	}
	if err := applyFinalModes(root, "rel", missingLayout, inv); KindOf(err) != KindDestinationNotWritable {
		t.Fatalf("KindOf(%v) = %q, want %q", err, KindOf(err), KindDestinationNotWritable)
	}
}

func TestPlaceV2ReceiptMembersMatchCoverage(t *testing.T) {
	layout := ExpectedLayout{
		Members: []ExpectedMember{
			{Path: "bin", Kind: MemberKindDirectory, FinalMode: 0o755},
			{Path: "bin/app", Kind: MemberKindRegular, FinalMode: 0o755},
		},
	}

	tests := []struct {
		name     string
		observed []ObservedMember
		recorded []ObservedMember
		want     bool
	}{
		{
			name: "exact match",
			observed: []ObservedMember{
				{Path: "bin", Kind: MemberKindDirectory, Mode: 0o755},
				{Path: "bin/app", Kind: MemberKindRegular, SHA256: "abc", Size: 10, Mode: 0o755},
			},
			recorded: []ObservedMember{
				{Path: "bin", Kind: MemberKindDirectory, Mode: 0o755},
				{Path: "bin/app", Kind: MemberKindRegular, SHA256: "abc", Size: 10, Mode: 0o755},
			},
			want: true,
		},
		{
			name: "legacy umask 0750 directory matches observed final 0755",
			observed: []ObservedMember{
				{Path: "bin", Kind: MemberKindDirectory, Mode: 0o755},
			},
			recorded: []ObservedMember{
				{Path: "bin", Kind: MemberKindDirectory, Mode: 0o750},
			},
			want: true,
		},
		{
			name: "legacy umask 0700 directory matches observed final 0755",
			observed: []ObservedMember{
				{Path: "bin", Kind: MemberKindDirectory, Mode: 0o755},
			},
			recorded: []ObservedMember{
				{Path: "bin", Kind: MemberKindDirectory, Mode: 0o700},
			},
			want: true,
		},
		{
			name: "directory missing owner rwx rejected",
			observed: []ObservedMember{
				{Path: "bin", Kind: MemberKindDirectory, Mode: 0o755},
			},
			recorded: []ObservedMember{
				{Path: "bin", Kind: MemberKindDirectory, Mode: 0o600},
			},
			want: false,
		},
		{
			name: "regular file mode mismatch rejected",
			observed: []ObservedMember{
				{Path: "bin/app", Kind: MemberKindRegular, SHA256: "abc", Size: 10, Mode: 0o755},
			},
			recorded: []ObservedMember{
				{Path: "bin/app", Kind: MemberKindRegular, SHA256: "abc", Size: 10, Mode: 0o750},
			},
			want: false,
		},
		{
			name: "length mismatch rejected",
			observed: []ObservedMember{
				{Path: "bin", Kind: MemberKindDirectory, Mode: 0o755},
			},
			recorded: nil,
			want:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := receiptMembersMatch(tc.observed, tc.recorded, layout); got != tc.want {
				t.Fatalf("receiptMembersMatch() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPlaceV2MemberHashCoverage(t *testing.T) {
	inv := &ObservedPayloadInventory{
		Members: []ObservedMember{
			{Path: "bin/app", Kind: MemberKindRegular, SHA256: "deadbeef", Size: 42},
		},
	}

	tests := []struct {
		name     string
		inv      *ObservedPayloadInventory
		path     string
		wantHash string
		wantSize int64
		wantErr  bool
	}{
		{name: "nil inventory", inv: nil, path: "bin/app", wantErr: true},
		{name: "found member", inv: inv, path: "bin/app", wantHash: "deadbeef", wantSize: 42},
		{name: "missing member", inv: inv, path: "bin/other", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotHash, gotSize, err := memberHash(tc.inv, tc.path)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotHash != tc.wantHash || gotSize != tc.wantSize {
				t.Fatalf("got (%q, %d), want (%q, %d)", gotHash, gotSize, tc.wantHash, tc.wantSize)
			}
		})
	}
}
