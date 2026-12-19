// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/driverfacts"
)

func TestPlatformV2ForCoverage(t *testing.T) {
	openCodeAMD64Vendor := "linux-x64-baseline"
	openCodeARM64Vendor := "linux-arm64"
	if hostLibc() == "musl" {
		openCodeAMD64Vendor = "linux-x64-baseline-musl"
		openCodeARM64Vendor = "linux-arm64-musl"
	}

	cases := []struct {
		name       string
		driver     string
		host       Platform
		wantPlat   PlatformV2
		wantVendor string
		wantKind   string
	}{
		{
			name:     "non-linux OS refused",
			driver:   DriverCodex,
			host:     Platform{OS: "darwin", Arch: "arm64"},
			wantKind: KindUnsupportedPlatform,
		},
		{
			name:     "windows OS refused",
			driver:   DriverGrok,
			host:     Platform{OS: "windows", Arch: "amd64"},
			wantKind: KindUnsupportedPlatform,
		},
		{
			name:       "codex linux amd64",
			driver:     DriverCodex,
			host:       Platform{OS: "linux", Arch: "amd64"},
			wantPlat:   PlatformV2{OS: "linux", Arch: "amd64", Libc: "musl"},
			wantVendor: "x86_64-unknown-linux-musl",
		},
		{
			name:       "codex linux arm64",
			driver:     DriverCodex,
			host:       Platform{OS: "linux", Arch: "arm64"},
			wantPlat:   PlatformV2{OS: "linux", Arch: "arm64", Libc: "musl"},
			wantVendor: "aarch64-unknown-linux-musl",
		},
		{
			name:     "codex unsupported arch",
			driver:   DriverCodex,
			host:     Platform{OS: "linux", Arch: "386"},
			wantKind: KindUnsupportedPlatform,
		},
		{
			name:       "grok linux amd64",
			driver:     DriverGrok,
			host:       Platform{OS: "linux", Arch: "amd64"},
			wantPlat:   PlatformV2{OS: "linux", Arch: "amd64", Libc: ""},
			wantVendor: "linux-x86_64",
		},
		{
			name:       "grok linux arm64",
			driver:     DriverGrok,
			host:       Platform{OS: "linux", Arch: "arm64"},
			wantPlat:   PlatformV2{OS: "linux", Arch: "arm64", Libc: ""},
			wantVendor: "linux-aarch64",
		},
		{
			name:     "grok unsupported arch",
			driver:   DriverGrok,
			host:     Platform{OS: "linux", Arch: "riscv64"},
			wantKind: KindUnsupportedPlatform,
		},
		{
			name:       "opencode linux amd64",
			driver:     DriverOpenCode,
			host:       Platform{OS: "linux", Arch: "amd64"},
			wantPlat:   PlatformV2{OS: "linux", Arch: "amd64", Libc: hostLibc()},
			wantVendor: openCodeAMD64Vendor,
		},
		{
			name:       "opencode linux arm64",
			driver:     DriverOpenCode,
			host:       Platform{OS: "linux", Arch: "arm64"},
			wantPlat:   PlatformV2{OS: "linux", Arch: "arm64", Libc: hostLibc()},
			wantVendor: openCodeARM64Vendor,
		},
		{
			name:     "opencode unsupported arch",
			driver:   DriverOpenCode,
			host:     Platform{OS: "linux", Arch: "s390x"},
			wantKind: KindUnsupportedPlatform,
		},
		{
			name:       "ollama linux amd64",
			driver:     DriverOllama,
			host:       Platform{OS: "linux", Arch: "amd64"},
			wantPlat:   PlatformV2{OS: "linux", Arch: "amd64"},
			wantVendor: "linux-amd64",
		},
		{
			name:       "gemini linux arm64",
			driver:     DriverGemini,
			host:       Platform{OS: "linux", Arch: "arm64"},
			wantPlat:   PlatformV2{OS: "linux", Arch: "arm64"},
			wantVendor: "linux-arm64",
		},
		{
			name:     "ollama unsupported arch",
			driver:   DriverOllama,
			host:     Platform{OS: "linux", Arch: "ppc64le"},
			wantKind: KindUnsupportedPlatform,
		},
		{
			name:       "cursor linux amd64",
			driver:     DriverCursor,
			host:       Platform{OS: "linux", Arch: "amd64"},
			wantPlat:   PlatformV2{OS: "linux", Arch: "amd64"},
			wantVendor: "linux-x64",
		},
		{
			name:       "cursor linux arm64",
			driver:     DriverCursor,
			host:       Platform{OS: "linux", Arch: "arm64"},
			wantPlat:   PlatformV2{OS: "linux", Arch: "arm64"},
			wantVendor: "linux-arm64",
		},
		{
			name:     "cursor unsupported arch",
			driver:   DriverCursor,
			host:     Platform{OS: "linux", Arch: "386"},
			wantKind: KindUnsupportedPlatform,
		},
		{
			name:     "unknown driver refused",
			driver:   "unknown-driver",
			host:     Platform{OS: "linux", Arch: "amd64"},
			wantKind: KindUnsupportedProvider,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotPlat, gotVendor, err := PlatformV2For(tc.driver, tc.host)
			if tc.wantKind != "" {
				if err == nil {
					t.Fatalf("PlatformV2For(%q, %+v) = (%+v, %q, nil), want error kind %q", tc.driver, tc.host, gotPlat, gotVendor, tc.wantKind)
				}
				if got := KindOf(err); got != tc.wantKind {
					t.Fatalf("KindOf(err) = %q, want %q (err=%v)", got, tc.wantKind, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("PlatformV2For(%q, %+v) unexpected error: %v", tc.driver, tc.host, err)
			}
			if gotPlat != tc.wantPlat {
				t.Errorf("platform = %+v, want %+v", gotPlat, tc.wantPlat)
			}
			if gotVendor != tc.wantVendor {
				t.Errorf("vendor = %q, want %q", gotVendor, tc.wantVendor)
			}
		})
	}
}

func TestPlatformV2ForRegistryDriverCoverage(t *testing.T) {
	orig := registryRow
	t.Cleanup(func() { registryRow = orig })

	registryRow = func(driver string) (driverfacts.Facts, driverfacts.RegistryEntry, bool) {
		if driver != "synthetic-registry-agent" {
			return driverfacts.Facts{}, driverfacts.RegistryEntry{}, false
		}
		return driverfacts.Facts{Key: driver, Program: "synth"}, driverfacts.RegistryEntry{
			Name:    "Synthetic Agent",
			Version: "1.0.0",
			Linux: map[string]driverfacts.RegistryBuild{
				"linux-x86_64": {},
			},
		}, true
	}

	t.Run("built amd64 arch succeeds", func(t *testing.T) {
		plat, vendor, err := PlatformV2For("synthetic-registry-agent", Platform{OS: "linux", Arch: "amd64"})
		if err != nil {
			t.Fatalf("PlatformV2For unexpected error: %v", err)
		}
		if plat != (PlatformV2{OS: "linux", Arch: "amd64"}) || vendor != "linux-x86_64" {
			t.Fatalf("got (%+v, %q), want (linux/amd64, linux-x86_64)", plat, vendor)
		}
	})

	t.Run("missing arm64 build refused", func(t *testing.T) {
		_, _, err := PlatformV2For("synthetic-registry-agent", Platform{OS: "linux", Arch: "arm64"})
		if got := KindOf(err); got != KindUnsupportedPlatform {
			t.Fatalf("KindOf(err) = %q, want %q (err=%v)", got, KindUnsupportedPlatform, err)
		}
	})

	t.Run("unknown arch refused", func(t *testing.T) {
		_, _, err := PlatformV2For("synthetic-registry-agent", Platform{OS: "linux", Arch: "386"})
		if got := KindOf(err); got != KindUnsupportedPlatform {
			t.Fatalf("KindOf(err) = %q, want %q (err=%v)", got, KindUnsupportedPlatform, err)
		}
	})
}

func TestValidateRequestV2Coverage(t *testing.T) {
	validRoot := filepath.Join(t.TempDir(), "tools")

	cases := []struct {
		name        string
		req         RequestV2
		wantKind    string
		wantContain string
	}{
		{
			name:        "declared prefix without declaration",
			req:         RequestV2{Driver: "declared-custom", DestRoot: validRoot},
			wantKind:    KindUnadmitted,
			wantContain: "declaration is required",
		},
		{
			name:        "empty driver",
			req:         RequestV2{Driver: "", DestRoot: validRoot},
			wantKind:    KindInvalidRequest,
			wantContain: "driver is required",
		},
		{
			name:        "unsupported driver",
			req:         RequestV2{Driver: "claude", DestRoot: validRoot},
			wantKind:    KindUnsupportedProvider,
			wantContain: "not a v2 installer",
		},
		{
			name:        "relative dest root",
			req:         RequestV2{Driver: DriverCodex, DestRoot: "relative/tools"},
			wantKind:    KindInvalidRequest,
			wantContain: "absolute, clean, non-root",
		},
		{
			name:        "unclean dest root",
			req:         RequestV2{Driver: DriverCodex, DestRoot: validRoot + "/../tools"},
			wantKind:    KindInvalidRequest,
			wantContain: "absolute, clean, non-root",
		},
		{
			name:        "filesystem root dest root",
			req:         RequestV2{Driver: DriverCodex, DestRoot: string(filepath.Separator)},
			wantKind:    KindInvalidRequest,
			wantContain: "absolute, clean, non-root",
		},
		{
			name: "valid codex request",
			req:  RequestV2{Driver: DriverCodex, DestRoot: validRoot},
		},
		{
			name: "valid grok request",
			req:  RequestV2{Driver: DriverGrok, DestRoot: validRoot},
		},
		{
			name: "valid opencode request",
			req:  RequestV2{Driver: DriverOpenCode, DestRoot: validRoot},
		},
		{
			name: "valid ollama request",
			req:  RequestV2{Driver: DriverOllama, DestRoot: validRoot},
		},
		{
			name: "valid gemini request",
			req:  RequestV2{Driver: DriverGemini, DestRoot: validRoot},
		},
		{
			name: "valid cursor request",
			req:  RequestV2{Driver: DriverCursor, DestRoot: validRoot},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateRequestV2(tc.req)
			if tc.wantKind == "" {
				if err != nil {
					t.Fatalf("validateRequestV2(%+v) unexpected error: %v", tc.req, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateRequestV2(%+v) = nil, want error kind %q", tc.req, tc.wantKind)
			}
			if got := KindOf(err); got != tc.wantKind {
				t.Errorf("KindOf(err) = %q, want %q (err=%v)", got, tc.wantKind, err)
			}
			if tc.wantContain != "" && !strings.Contains(err.Error(), tc.wantContain) {
				t.Errorf("err = %q, want substring %q", err.Error(), tc.wantContain)
			}
		})
	}
}
