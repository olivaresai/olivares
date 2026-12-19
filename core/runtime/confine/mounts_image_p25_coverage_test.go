// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestNewOwnTempSourceAndValidOwnTempSourceP25(t *testing.T) {
	first, err := NewOwnTempSource()
	if err != nil {
		t.Fatalf("NewOwnTempSource() error = %v", err)
	}
	second, err := NewOwnTempSource()
	if err != nil {
		t.Fatalf("second NewOwnTempSource() error = %v", err)
	}
	if first == second {
		t.Fatalf("expected distinct random own-temp sources, got duplicate %q", first)
	}
	if !strings.HasPrefix(first, ownTempPrefix) {
		t.Fatalf("expected prefix %q, got %q", ownTempPrefix, first)
	}
	if !validOwnTempSource(first) {
		t.Fatalf("validOwnTempSource(%q) = false, want true", first)
	}

	cases := []struct {
		name   string
		source string
		want   bool
	}{
		{name: "valid_lowercase_hex", source: ownTempPrefix + "0123456789abcdef0123456789abcdef", want: true},
		{name: "empty", source: "", want: false},
		{name: "wrong_prefix", source: "other-tmp-0123456789abcdef0123456789abcdef", want: false},
		{name: "too_short", source: ownTempPrefix + "0123456789abcdef", want: false},
		{name: "too_long", source: ownTempPrefix + "0123456789abcdef0123456789abcdef00", want: false},
		{name: "uppercase_hex_rejected", source: ownTempPrefix + "0123456789ABCDEF0123456789abcdef", want: false},
		{name: "non_hex_rejected", source: ownTempPrefix + "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := validOwnTempSource(tc.source); got != tc.want {
				t.Fatalf("validOwnTempSource(%q) = %v, want %v", tc.source, got, tc.want)
			}
		})
	}
}

func TestImageDescriptorP25(t *testing.T) {
	cases := []struct {
		name   string
		argv0  string
		wantFD int
		wantOK bool
	}{
		{name: "valid_fd_3", argv0: "/proc/self/fd/3", wantFD: 3, wantOK: true},
		{name: "valid_fd_42", argv0: "/proc/self/fd/42", wantFD: 42, wantOK: true},
		{name: "stdin_rejected", argv0: "/proc/self/fd/0", wantFD: 0, wantOK: false},
		{name: "stdout_rejected", argv0: "/proc/self/fd/1", wantFD: 1, wantOK: false},
		{name: "stderr_rejected", argv0: "/proc/self/fd/2", wantFD: 2, wantOK: false},
		{name: "negative_rejected", argv0: "/proc/self/fd/-3", wantFD: -3, wantOK: false},
		{name: "leading_zero_rejected", argv0: "/proc/self/fd/03", wantFD: 3, wantOK: false},
		{name: "plus_prefix_rejected", argv0: "/proc/self/fd/+3", wantFD: 3, wantOK: false},
		{name: "non_numeric", argv0: "/proc/self/fd/abc", wantFD: 0, wantOK: false},
		{name: "trailing_slash", argv0: "/proc/self/fd/3/", wantFD: 0, wantOK: false},
		{name: "wrong_prefix", argv0: "/usr/bin/olivares", wantFD: 0, wantOK: false},
		{name: "empty", argv0: "", wantFD: 0, wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fd, ok := ImageDescriptor(tc.argv0)
			if ok != tc.wantOK || fd != tc.wantFD {
				t.Fatalf("ImageDescriptor(%q) = (%d, %v), want (%d, %v)", tc.argv0, fd, ok, tc.wantFD, tc.wantOK)
			}
		})
	}
}

func TestSelfImageAndImageReplacedP25(t *testing.T) {
	img, err := SelfImage()
	if err != nil {
		t.Fatalf("SelfImage() error = %v", err)
	}
	if strings.TrimSpace(img) == "" {
		t.Fatal("SelfImage() returned empty path")
	}
	if ImageReplaced() {
		t.Fatal("ImageReplaced() = true for an unreplaced test binary, want false")
	}
	if mismatch := ReleaseMismatch(); mismatch != "" {
		t.Fatalf("ReleaseMismatch() = %q, want empty string", mismatch)
	}
	if EngineReplaced == "" || EngineReplacedRemedy == "" {
		t.Fatal("expected non-empty EngineReplaced and EngineReplacedRemedy constants")
	}
}

func TestMountsAndPrivateTempJSONOmissionP25(t *testing.T) {
	if ReadOnlyFilesLimit != 10000 {
		t.Fatalf("ReadOnlyFilesLimit = %d, want 10000", ReadOnlyFilesLimit)
	}
	if ErrNodeDirectoryChanged == nil || ErrMountsUnavailable == nil || ErrProcessViewUnavailable == nil {
		t.Fatal("expected non-nil confinement sentinel errors")
	}

	m := Mounts{
		ReadOnly:      []string{"/etc/hosts"},
		ReadOnlyFiles: []string{"/var/lib/app"},
		Pin:           []string{"/srv/work"},
		Hide:          []string{"/run/user/1000"},
		Isolate:       []DirIsolate{{Root: "/srv/homes", Keep: "/srv/homes/alice"}},
		Create:        []Node{{Path: "/etc/hosts", Content: "127.0.0.1 localhost"}},
		Copies:        []DirCopy{{Path: "/etc/ssh", Files: []FileCopy{{Name: "config", Content: []byte("Host *\n")}}}},
		Refused:       errors.New("hard-linked file"),
		Over:          []BindOver{{Source: "/opt/bin/stub", Target: "/usr/bin/target"}},
	}

	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("json.Marshal(Mounts) error = %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(Mounts) error = %v", err)
	}
	if _, exists := decoded["Create"]; exists {
		t.Fatal("expected Create field to be omitted from Mounts JSON")
	}
	if _, exists := decoded["Refused"]; exists {
		t.Fatal("expected Refused field to be omitted from Mounts JSON")
	}

	var roundTrip Mounts
	if err := json.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatalf("json.Unmarshal into Mounts error = %v", err)
	}
	if len(roundTrip.Create) != 0 || roundTrip.Refused != nil {
		t.Fatalf("expected json:\"-\" fields to stay zero on decode, got Create=%v Refused=%v", roundTrip.Create, roundTrip.Refused)
	}
	if len(roundTrip.Isolate) != 1 || roundTrip.Isolate[0].Keep != "/srv/homes/alice" {
		t.Fatalf("unexpected Isolate round-trip: %+v", roundTrip.Isolate)
	}
	if len(roundTrip.Over) != 1 || roundTrip.Over[0].Target != "/usr/bin/target" {
		t.Fatalf("unexpected Over round-trip: %+v", roundTrip.Over)
	}

	pt := PrivateTemp{
		Cover: []string{"/tmp", "/var/tmp"},
		Keep:  []string{"/tmp/session-1"},
		Own: &OwnTemp{
			At:     []string{"/tmp"},
			Source: ownTempPrefix + "0123456789abcdef0123456789abcdef",
			Size:   64 << 20,
			Inodes: 4096,
			Label:  "system_u:object_r:tmp_t:s0",
		},
	}
	ptRaw, err := json.Marshal(pt)
	if err != nil {
		t.Fatalf("json.Marshal(PrivateTemp) error = %v", err)
	}
	var ptOut PrivateTemp
	if err := json.Unmarshal(ptRaw, &ptOut); err != nil {
		t.Fatalf("json.Unmarshal(PrivateTemp) error = %v", err)
	}
	if ptOut.Own == nil || ptOut.Own.Size != 64<<20 || ptOut.Own.Inodes != 4096 || ptOut.Own.Label != "system_u:object_r:tmp_t:s0" {
		t.Fatalf("unexpected PrivateTemp.Own round-trip: %+v", ptOut.Own)
	}
}
