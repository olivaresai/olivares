// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"reflect"
	"strings"
	"testing"
)

func TestReleaseRepositoryCoverage(t *testing.T) {
	tests := []struct {
		name   string
		driver string
		want   string
	}{
		{name: "opencode", driver: DriverOpenCode, want: strings.Join([]string{"anomalyco", DriverOpenCode}, "/")},
		{name: "ollama", driver: DriverOllama, want: "ollama/ollama"},
		{name: "codex", driver: DriverCodex, want: "openai/codex"},
		{name: "gemini", driver: DriverGemini, want: "google-gemini/gemini-cli"},
		{name: "unknown", driver: "unknown-driver", want: ""},
		{name: "empty", driver: "", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := releaseRepository(tc.driver); got != tc.want {
				t.Fatalf("releaseRepository(%q) = %q, want %q", tc.driver, got, tc.want)
			}
		})
	}
}

func TestReleaseChecksumFileCoverage(t *testing.T) {
	tests := []struct {
		name   string
		driver string
		want   string
	}{
		{name: "codex", driver: DriverCodex, want: "codex-package_SHA256SUMS"},
		{name: "ollama", driver: DriverOllama, want: "sha256sum.txt"},
		{name: "opencode", driver: DriverOpenCode, want: ""},
		{name: "gemini", driver: DriverGemini, want: ""},
		{name: "unknown", driver: "other", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := releaseChecksumFile(tc.driver); got != tc.want {
				t.Fatalf("releaseChecksumFile(%q) = %q, want %q", tc.driver, got, tc.want)
			}
		})
	}
}

func TestReleaseTagPrefixCoverage(t *testing.T) {
	tests := []struct {
		name   string
		driver string
		want   string
	}{
		{name: "codex", driver: DriverCodex, want: "rust-v"},
		{name: "opencode", driver: DriverOpenCode, want: "v"},
		{name: "ollama", driver: DriverOllama, want: "v"},
		{name: "gemini", driver: DriverGemini, want: "v"},
		{name: "other", driver: "custom", want: "v"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := releaseTagPrefix(tc.driver); got != tc.want {
				t.Fatalf("releaseTagPrefix(%q) = %q, want %q", tc.driver, got, tc.want)
			}
		})
	}
}

func TestReleaseAssetNameCoverage(t *testing.T) {
	tests := []struct {
		name   string
		driver string
		vendor string
		want   string
	}{
		{name: "gemini", driver: DriverGemini, vendor: "linux-amd64", want: "gemini-cli-bundle.zip"},
		{name: "codex", driver: DriverCodex, vendor: "x86_64-unknown-linux-musl", want: "codex-package-x86_64-unknown-linux-musl.tar.gz"},
		{name: "opencode", driver: DriverOpenCode, vendor: "linux-x64-baseline", want: "opencode-linux-x64-baseline.tar.gz"},
		{name: "ollama", driver: DriverOllama, vendor: "linux-amd64", want: "ollama-linux-amd64.tar.zst"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := releaseAssetName(tc.driver, tc.vendor); got != tc.want {
				t.Fatalf("releaseAssetName(%q, %q) = %q, want %q", tc.driver, tc.vendor, got, tc.want)
			}
		})
	}
}

func TestReleaseArchiveLayoutCoverage(t *testing.T) {
	tests := []struct {
		name           string
		driver         string
		wantID         string
		wantEntryPoint string
		wantMembers    int
		wantMaxMembers int
	}{
		{
			name:           "opencode",
			driver:         DriverOpenCode,
			wantID:         LayoutIDOpenCodeArchiveV1,
			wantEntryPoint: "bin/opencode",
			wantMembers:    2,
			wantMaxMembers: 2,
		},
		{
			name:           "codex",
			driver:         DriverCodex,
			wantID:         LayoutIDCodexReleasePackageV1,
			wantEntryPoint: "bin/codex",
			wantMembers:    3,
			wantMaxMembers: 128,
		},
		{
			name:           "ollama",
			driver:         DriverOllama,
			wantID:         LayoutIDOllamaArchiveV1,
			wantEntryPoint: "bin/ollama",
			wantMembers:    4,
			wantMaxMembers: 512,
		},
		{
			name:           "gemini",
			driver:         DriverGemini,
			wantID:         LayoutIDGeminiBundleV1,
			wantEntryPoint: "bin/gemini",
			wantMembers:    5,
			wantMaxMembers: 1024,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := releaseArchiveLayout(tc.driver)
			if got.ID != tc.wantID {
				t.Fatalf("ID = %q, want %q", got.ID, tc.wantID)
			}
			if got.EntryPoint != tc.wantEntryPoint {
				t.Fatalf("EntryPoint = %q, want %q", got.EntryPoint, tc.wantEntryPoint)
			}
			if len(got.Members) != tc.wantMembers {
				t.Fatalf("len(Members) = %d, want %d", len(got.Members), tc.wantMembers)
			}
			if got.Limits.MaxMembers != tc.wantMaxMembers {
				t.Fatalf("Limits.MaxMembers = %d, want %d", got.Limits.MaxMembers, tc.wantMaxMembers)
			}
		})
	}
}

func TestReleaseArchiveLayoutIDCoverage(t *testing.T) {
	tests := []struct {
		name string
		id   string
		want bool
	}{
		{name: "gemini", id: LayoutIDGeminiBundleV1, want: true},
		{name: "opencode", id: LayoutIDOpenCodeArchiveV1, want: true},
		{name: "ollama", id: LayoutIDOllamaArchiveV1, want: true},
		{name: "codex-v1", id: LayoutIDCodexArchiveV1, want: true},
		{name: "codex-release-package", id: LayoutIDCodexReleasePackageV1, want: true},
		{name: "grok", id: LayoutIDGrokBinV1, want: false},
		{name: "empty", id: "", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := releaseArchiveLayoutID(tc.id); got != tc.want {
				t.Fatalf("releaseArchiveLayoutID(%q) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
}

func TestValidateReleaseArchiveLayoutCoverage(t *testing.T) {
	codexV1, codexAsset := codexArchiveV1("x86_64-unknown-linux-musl")
	if codexAsset != "codex-x86_64-unknown-linux-musl.tar.gz" {
		t.Fatalf("codexArchiveV1 asset = %q", codexAsset)
	}

	mutatedCodexV1 := codexV1
	mutatedCodexV1.Limits.MaxMembers = 99

	mutatedOpenCode := releaseArchiveLayout(DriverOpenCode)
	mutatedOpenCode.EntryPoint = "bin/other"

	tests := []struct {
		name     string
		layout   ExpectedLayout
		wantKind string
	}{
		{name: "opencode current", layout: releaseArchiveLayout(DriverOpenCode)},
		{name: "opencode pre-1.0.1", layout: openCodeArchiveBefore101()},
		{name: "codex release package", layout: releaseArchiveLayout(DriverCodex)},
		{name: "codex v1", layout: codexV1},
		{name: "ollama", layout: releaseArchiveLayout(DriverOllama)},
		{name: "gemini", layout: releaseArchiveLayout(DriverGemini)},
		{name: "codex v1 mutated", layout: mutatedCodexV1, wantKind: KindInvalidRequest},
		{name: "opencode mutated", layout: mutatedOpenCode, wantKind: KindInvalidRequest},
		{name: "empty layout", layout: ExpectedLayout{}, wantKind: KindInvalidRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateReleaseArchiveLayout(tc.layout)
			if tc.wantKind == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if got := KindOf(err); got != tc.wantKind {
				t.Fatalf("KindOf(%v) = %q, want %q", err, got, tc.wantKind)
			}
		})
	}
}

func TestValidateOllamaFetchedCoverage(t *testing.T) {
	validSHA := strings.Repeat("a", 64)
	tests := []struct {
		name     string
		fetched  FetchedObjectExpectation
		wantKind string
	}{
		{
			name: "valid exact",
			fetched: FetchedObjectExpectation{
				DigestState: DigestStateExact,
				SHA256:      validSHA,
				SizeState:   SizeStateExact,
				Size:        1024,
				MaxSize:     maxReleaseArchiveBytes,
			},
		},
		{
			name: "unknown digest state",
			fetched: FetchedObjectExpectation{
				DigestState: DigestStateUnknown,
				SHA256:      validSHA,
				SizeState:   SizeStateExact,
				Size:        1024,
				MaxSize:     maxReleaseArchiveBytes,
			},
			wantKind: KindInvalidRequest,
		},
		{
			name: "bad sha256",
			fetched: FetchedObjectExpectation{
				DigestState: DigestStateExact,
				SHA256:      "not-a-sha256",
				SizeState:   SizeStateExact,
				Size:        1024,
				MaxSize:     maxReleaseArchiveBytes,
			},
			wantKind: KindInvalidRequest,
		},
		{
			name: "bounded size state",
			fetched: FetchedObjectExpectation{
				DigestState: DigestStateExact,
				SHA256:      validSHA,
				SizeState:   SizeStateBounded,
				Size:        1024,
				MaxSize:     maxReleaseArchiveBytes,
			},
			wantKind: KindInvalidRequest,
		},
		{
			name: "zero size",
			fetched: FetchedObjectExpectation{
				DigestState: DigestStateExact,
				SHA256:      validSHA,
				SizeState:   SizeStateExact,
				Size:        0,
				MaxSize:     maxReleaseArchiveBytes,
			},
			wantKind: KindInvalidRequest,
		},
		{
			name: "size exceeds max",
			fetched: FetchedObjectExpectation{
				DigestState: DigestStateExact,
				SHA256:      validSHA,
				SizeState:   SizeStateExact,
				Size:        maxReleaseArchiveBytes + 1,
				MaxSize:     maxReleaseArchiveBytes,
			},
			wantKind: KindInvalidRequest,
		},
		{
			name: "wrong max size cap",
			fetched: FetchedObjectExpectation{
				DigestState: DigestStateExact,
				SHA256:      validSHA,
				SizeState:   SizeStateExact,
				Size:        1024,
				MaxSize:     1 << 20,
			},
			wantKind: KindInvalidRequest,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateOllamaFetched(tc.fetched)
			if tc.wantKind == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if got := KindOf(err); got != tc.wantKind {
				t.Fatalf("KindOf(%v) = %q, want %q", err, got, tc.wantKind)
			}
		})
	}
}

func TestValidateReleaseArchiveSelectionCoverage(t *testing.T) {
	validSHA := strings.Repeat("b", 64)
	pinnedOrigins := []string{
		"https://api.github.com",
		"https://github.com",
		"https://release-assets.githubusercontent.com",
	}
	pinnedRedirects := RedirectPolicyV2{
		MaxHops:        3,
		AllowedOrigins: []string{"https://release-assets.githubusercontent.com"},
	}

	makeOllamaSelection := func() SelectionV2 {
		layout := releaseArchiveLayout(DriverOllama)
		return SelectionV2{
			Driver:          DriverOllama,
			Version:         "0.6.1",
			Platform:        PlatformV2{OS: "linux", Arch: "amd64"},
			VendorPlatform:  "linux-amd64",
			PackagePolicyID: PackagePolicyReleaseArchiveV1,
			Verification: VerificationProfileV2{
				Kind: VerificationGitHubReleaseSHA256,
			},
			FetchedObject: FetchedObjectExpectation{
				DigestState: DigestStateExact,
				SHA256:      validSHA,
				SizeState:   SizeStateExact,
				Size:        4096,
				MaxSize:     layout.Limits.MaxCompressedBytes,
			},
			Layout: layout,
			Source: SourcePolicyV2{
				Kind:           SourceOfficial,
				Pointer:        URLRef{State: URLStatePresent, URL: "https://github.com/ollama/ollama/releases/latest"},
				Checksums:      URLRef{State: URLStatePresent, URL: "https://github.com/ollama/ollama/releases/download/v0.6.1/sha256sum.txt"},
				Package:        URLRef{State: URLStatePresent, URL: "https://github.com/ollama/ollama/releases/download/v0.6.1/ollama-linux-amd64.tar.zst"},
				AllowedOrigins: append([]string(nil), pinnedOrigins...),
				Redirects:      pinnedRedirects,
			},
		}
	}

	makeCodexV1Selection := func() SelectionV2 {
		layout, asset := codexArchiveV1("x86_64-unknown-linux-musl")
		tagURL := "https://api.github.com/repos/openai/codex/releases/tags/rust-v0.1.0"
		return SelectionV2{
			Driver:          DriverCodex,
			Version:         "0.1.0",
			Platform:        PlatformV2{OS: "linux", Arch: "amd64", Libc: "musl"},
			VendorPlatform:  "x86_64-unknown-linux-musl",
			PackagePolicyID: PackagePolicyReleaseArchiveV1,
			Verification: VerificationProfileV2{
				Kind: VerificationGitHubReleaseSHA256,
			},
			FetchedObject: FetchedObjectExpectation{
				DigestState: DigestStateExact,
				SHA256:      validSHA,
				SizeState:   SizeStateExact,
				Size:        4096,
				MaxSize:     layout.Limits.MaxCompressedBytes,
			},
			Layout: layout,
			Source: SourcePolicyV2{
				Kind:           SourceOfficial,
				Pointer:        URLRef{State: URLStatePresent, URL: tagURL},
				Checksums:      URLRef{State: URLStatePresent, URL: tagURL},
				Package:        URLRef{State: URLStatePresent, URL: "https://github.com/openai/codex/releases/download/rust-v0.1.0/" + asset},
				AllowedOrigins: append([]string(nil), pinnedOrigins...),
				Redirects:      pinnedRedirects,
			},
		}
	}

	tests := []struct {
		name     string
		build    func() SelectionV2
		wantKind string
	}{
		{name: "valid ollama checksum file", build: makeOllamaSelection},
		{name: "valid codex v1 api tag", build: makeCodexV1Selection},
		{
			name: "unsupported platform os",
			build: func() SelectionV2 {
				s := makeOllamaSelection()
				s.Platform.OS = "darwin"
				return s
			},
			wantKind: KindUnsupportedPlatform,
		},
		{
			name: "mismatched vendor platform",
			build: func() SelectionV2 {
				s := makeOllamaSelection()
				s.VendorPlatform = "linux-arm64"
				return s
			},
			wantKind: KindInvalidRequest,
		},
		{
			name: "wrong package policy",
			build: func() SelectionV2 {
				s := makeOllamaSelection()
				s.PackagePolicyID = PackagePolicyOriginOnlyV1
				return s
			},
			wantKind: KindInvalidRequest,
		},
		{
			name: "non-nil cosign refused",
			build: func() SelectionV2 {
				s := makeOllamaSelection()
				s.Verification.Cosign = &CosignProfileV2{ID: "cosign"}
				return s
			},
			wantKind: KindInvalidRequest,
		},
		{
			name: "unbounded fetched max size",
			build: func() SelectionV2 {
				s := makeOllamaSelection()
				s.FetchedObject.MaxSize = 1024
				return s
			},
			wantKind: KindInvalidRequest,
		},
		{
			name: "wrong layout for driver",
			build: func() SelectionV2 {
				s := makeOllamaSelection()
				s.Layout = releaseArchiveLayout(DriverGemini)
				s.FetchedObject.MaxSize = s.Layout.Limits.MaxCompressedBytes
				return s
			},
			wantKind: KindInvalidRequest,
		},
		{
			name: "wrong checksums url",
			build: func() SelectionV2 {
				s := makeOllamaSelection()
				s.Source.Checksums.URL = "https://example.invalid/sha256sum.txt"
				return s
			},
			wantKind: KindInvalidRequest,
		},
		{
			name: "wrong pointer url",
			build: func() SelectionV2 {
				s := makeOllamaSelection()
				s.Source.Pointer.URL = "https://example.invalid/latest"
				return s
			},
			wantKind: KindInvalidRequest,
		},
		{
			name: "wrong package url",
			build: func() SelectionV2 {
				s := makeOllamaSelection()
				s.Source.Package.URL = "https://github.com/ollama/ollama/releases/download/v0.6.1/other.tar.zst"
				return s
			},
			wantKind: KindInvalidRequest,
		},
		{
			name: "wrong redirect hops",
			build: func() SelectionV2 {
				s := makeOllamaSelection()
				s.Source.Redirects.MaxHops = 5
				return s
			},
			wantKind: KindInvalidRequest,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.build().validateReleaseArchiveSelection()
			if tc.wantKind == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if got := KindOf(err); got != tc.wantKind {
				t.Fatalf("KindOf(%v) = %q, want %q", err, got, tc.wantKind)
			}
		})
	}
}

func TestReleaseArchivePathCoverage(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "simple relative", raw: "bin/codex", want: "bin/codex"},
		{name: "dot-slash prefix", raw: "./bin/codex", want: "bin/codex"},
		{name: "trailing slash dir", raw: "./lib/ollama/", want: "lib/ollama"},
		{name: "root dot", raw: ".", want: ""},
		{name: "root dot-slash", raw: "./", want: ""},
		{name: "empty", raw: "", want: ""},
		{name: "absolute path", raw: "/bin/codex", wantErr: true},
		{name: "backslash", raw: `bin\codex`, wantErr: true},
		{name: "nul byte", raw: "bin/codex\x00", wantErr: true},
		{name: "newline", raw: "bin/codex\n", wantErr: true},
		{name: "carriage return", raw: "bin/codex\r", wantErr: true},
		{name: "parent traversal", raw: "../etc/passwd", wantErr: true},
		{name: "embedded parent", raw: "bin/../etc/passwd", wantErr: true},
		{name: "double slash", raw: "bin//codex", wantErr: true},
		{name: "exceeds max path bytes", raw: strings.Repeat("a", maxV2PathBytes+1), wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := releaseArchivePath(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("releaseArchivePath(%q) = %q, want error", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("releaseArchivePath(%q) error = %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("releaseArchivePath(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestReleaseArchiveMemberCoverage(t *testing.T) {
	tests := []struct {
		name   string
		driver string
		member string
		want   bool
	}{
		{name: "opencode bin dir", driver: DriverOpenCode, member: "bin", want: true},
		{name: "opencode binary", driver: DriverOpenCode, member: "bin/opencode", want: true},
		{name: "opencode unexpected lib", driver: DriverOpenCode, member: "lib/opencode", want: false},
		{name: "codex main binary", driver: DriverCodex, member: "bin/codex", want: true},
		{name: "codex helper host", driver: DriverCodex, member: "bin/codex-code-mode-host", want: true},
		{name: "codex exec server", driver: DriverCodex, member: "bin/codex-exec-server", want: true},
		{name: "codex unexpected file", driver: DriverCodex, member: "bin/other", want: false},
		{name: "gemini nested lib file", driver: DriverGemini, member: "lib/gemini/gemini.js", want: true},
		{name: "gemini unexpected file", driver: DriverGemini, member: "share/doc", want: false},
		{name: "ollama nested lib file", driver: DriverOllama, member: "lib/ollama/libggml.so", want: true},
		{name: "ollama unexpected binary", driver: DriverOllama, member: "bin/other", want: false},
		{name: "declared driver binary", driver: "declared-demo", member: "bin/demo", want: true},
		{name: "declared driver nested lib", driver: "declared-demo", member: "lib/demo/index.js", want: true},
		{name: "declared driver unexpected", driver: "declared-demo", member: "etc/demo.conf", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := releaseArchiveMember(tc.driver, tc.member); got != tc.want {
				t.Fatalf("releaseArchiveMember(%q, %q) = %v, want %v", tc.driver, tc.member, got, tc.want)
			}
		})
	}
	if !reflect.DeepEqual(openCodeArchiveBefore101().Members, releaseArchiveLayout(DriverOpenCode).Members) {
		t.Fatal("openCodeArchiveBefore101 should preserve OpenCode layout members")
	}
}
