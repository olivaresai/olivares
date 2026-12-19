// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package driverfacts

import (
	"slices"
	"strings"
	"testing"
)

func TestNPMMatchesMatrix(t *testing.T) {
	cases := []struct {
		name  string
		list  []string
		value string
		want  bool
	}{
		{name: "empty matches any", list: nil, value: "linux", want: true},
		{name: "positive match", list: []string{"darwin", "linux"}, value: "linux", want: true},
		{name: "positive miss", list: []string{"darwin", "win32"}, value: "linux", want: false},
		{name: "negation excludes match", list: []string{"!linux"}, value: "linux", want: false},
		{name: "negation allows others", list: []string{"!darwin", "!win32"}, value: "linux", want: true},
		{name: "mixed positive and negation excludes", list: []string{"linux", "!linux"}, value: "linux", want: false},
		{name: "mixed positive and negation allows", list: []string{"!darwin", "linux"}, value: "linux", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := npmMatches(tc.list, tc.value); got != tc.want {
				t.Fatalf("npmMatches(%v, %q) = %v, want %v", tc.list, tc.value, got, tc.want)
			}
		})
	}
}

func TestRegistryNPMForAndBuildHelpers(t *testing.T) {
	npm := RegistryNPM{
		Package: "@scope/agent",
		Bin:     "agent-cli",
		BinPath: "bin/index.js",
		Args:    []string{"--stdio"},
		Env:     map[string]string{"NO_COLOR": "1"},
		Packages: []RegistryNPMPackage{
			{Path: "node_modules/@scope/agent", OS: nil, CPU: nil, Libc: nil},
			{Path: "node_modules/native-x64", OS: []string{"linux"}, CPU: []string{"x64"}, Libc: []string{"glibc"}, Optional: true},
			{Path: "node_modules/native-arm64", OS: []string{"linux"}, CPU: []string{"arm64"}, Libc: []string{"glibc"}, Optional: true},
			{Path: "node_modules/darwin-only", OS: []string{"darwin"}, Optional: true},
		},
	}

	t.Run("unknown platform rejected", func(t *testing.T) {
		if _, err := npm.For("freebsd-x86_64"); err == nil {
			t.Fatal("expected error for unknown platform")
		}
	})

	t.Run("linux-x86_64 selects matching packages in order", func(t *testing.T) {
		pkgs, err := npm.For("linux-x86_64")
		if err != nil {
			t.Fatalf("For(linux-x86_64): %v", err)
		}
		if len(pkgs) != 2 || pkgs[0].Path != "node_modules/@scope/agent" || pkgs[1].Path != "node_modules/native-x64" {
			t.Fatalf("got packages %+v", pkgs)
		}
	})

	t.Run("linux-aarch64 selects arm64 optional package", func(t *testing.T) {
		pkgs, err := npm.For("linux-aarch64")
		if err != nil {
			t.Fatalf("For(linux-aarch64): %v", err)
		}
		if len(pkgs) != 2 || pkgs[1].Path != "node_modules/native-arm64" {
			t.Fatalf("got packages %+v", pkgs)
		}
	})

	t.Run("required non-matching package fails", func(t *testing.T) {
		bad := npm
		bad.Packages = []RegistryNPMPackage{{Path: "node_modules/win-req", OS: []string{"win32"}, Optional: false}}
		if _, err := bad.For("linux-x86_64"); err == nil || !strings.Contains(err.Error(), "required") {
			t.Fatalf("err = %v, want required platform error", err)
		}
	})

	t.Run("build, CmdPath, NPMPackagePath and RegistryProgram", func(t *testing.T) {
		b := npm.build()
		if got := NPMPackagePath("@scope/agent"); got != "node_modules/@scope/agent" {
			t.Fatalf("NPMPackagePath = %q", got)
		}
		if got := b.CmdPath(); got != "node_modules/@scope/agent/bin/index.js" {
			t.Fatalf("CmdPath = %q", got)
		}
		if got := RegistryProgram(b); got != "agent-cli" {
			t.Fatalf("RegistryProgram(npm) = %q, want agent-cli", got)
		}
		archiveBuild := RegistryBuild{Cmd: "./bin/my-agent"}
		if got := RegistryProgram(archiveBuild); got != "my-agent" {
			t.Fatalf("RegistryProgram(archive) = %q, want my-agent", got)
		}
	})
}

func TestNodeRangeEdgeCases(t *testing.T) {
	cases := []struct {
		name    string
		engines string
		want    []NodeAlternative
		wantErr bool
	}{
		{name: "empty", engines: "", want: nil},
		{name: "whitespace only", engines: "   ", want: nil},
		{name: "gte full semver", engines: ">=18.12.0", want: []NodeAlternative{{Min: [3]int{18, 12, 0}}}},
		{name: "gte major with v prefix", engines: ">=v22", want: []NodeAlternative{{Min: [3]int{22, 0, 0}}}},
		{name: "caret bound sets BelowMajor", engines: "^20.1.2", want: []NodeAlternative{{Min: [3]int{20, 1, 2}, BelowMajor: 21}}},
		{
			name:    "multiple alternatives",
			engines: "^18.18.0 || >=20.0.0",
			want: []NodeAlternative{
				{Min: [3]int{18, 18, 0}, BelowMajor: 19},
				{Min: [3]int{20, 0, 0}},
			},
		},
		{name: "exact pin rejected", engines: "20.0.0", wantErr: true},
		{name: "tilde operator rejected", engines: "~18.0.0", wantErr: true},
		{name: "upper bound rejected", engines: "<22.0.0", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NodeRange(tc.engines)
			if (err != nil) != tc.wantErr {
				t.Fatalf("NodeRange(%q) err = %v, wantErr=%v", tc.engines, err, tc.wantErr)
			}
			if !tc.wantErr && !slices.Equal(got, tc.want) {
				t.Fatalf("NodeRange(%q) = %+v, want %+v", tc.engines, got, tc.want)
			}
		})
	}
}

func TestParseRegistryValidationErrors(t *testing.T) {
	validSHA := strings.Repeat("a", 64)
	validSRI := "sha512-" + strings.Repeat("A", 86) + "=="

	cases := []struct {
		name    string
		body    string
		wantSub string
	}{
		{
			name:    "invalid JSON",
			body:    "{bad",
			wantSub: "acp_registry.json",
		},
		{
			name:    "trailing second JSON value",
			body:    `{"source":"x","agents":{}}{"extra":1}`,
			wantSub: "more than one JSON value",
		},
		{
			name:    "unknown field rejected",
			body:    `{"source":"x","unknown":1,"agents":{}}`,
			wantSub: "unknown field",
		},
		{
			name:    "missing read date",
			body:    `{"source":"x","agents":{"a":{"name":"A","version":"1.0.0","linux":{"linux-x86_64":{"archive":"https://example.test/a.tgz","sha256":"` + validSHA + `","size":10,"cmd":"./a"}}}}}`,
			wantSub: "day it was read",
		},
		{
			name:    "unknown platform",
			body:    `{"source":"x","agents":{"a":{"name":"A","version":"1.0.0","read":"2026-07-01","linux":{"darwin-arm64":{"archive":"https://example.test/a.tgz","sha256":"` + validSHA + `","size":10,"cmd":"./a"}}}}}`,
			wantSub: "platform",
		},
		{
			name:    "non-https archive",
			body:    `{"source":"x","agents":{"a":{"name":"A","version":"1.0.0","read":"2026-07-01","linux":{"linux-x86_64":{"archive":"http://example.test/a.tgz","sha256":"` + validSHA + `","size":10,"cmd":"./a"}}}}}`,
			wantSub: "not an https address",
		},
		{
			name:    "control character in args",
			body:    `{"source":"x","agents":{"a":{"name":"A","version":"1.0.0","read":"2026-07-01","linux":{"linux-x86_64":{"archive":"https://example.test/a.tgz","sha256":"` + validSHA + `","size":10,"cmd":"./a","args":["ok","bad\narg"]}}}}}`,
			wantSub: "control character",
		},
		{
			name:    "invalid env variable name",
			body:    `{"source":"x","agents":{"a":{"name":"A","version":"1.0.0","read":"2026-07-01","linux":{"linux-x86_64":{"archive":"https://example.test/a.tgz","sha256":"` + validSHA + `","size":10,"cmd":"./a","env":{"lowercase":"1"}}}}}}`,
			wantSub: "not a plain variable",
		},
		{
			name:    "npm tree missing agent root package",
			body:    `{"source":"x","agents":{"a":{"name":"A","version":"1.0.0","read":"2026-07-01","npm":{"package":"my-agent","bin":"my-agent","bin_path":"bin/run.js","node":">=18.0.0","packages":[{"path":"node_modules/other-pkg","tarball":"https://registry.npmjs.org/other.tgz","integrity":"` + validSRI + `","size":100}]}}}}`,
			wantSub: "locks no node_modules/my-agent",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseRegistry([]byte(tc.body))
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("parseRegistry err = %v, want substring %q", err, tc.wantSub)
			}
		})
	}
}

func TestRegistryLookupUnknownAndDefensiveCopy(t *testing.T) {
	if _, ok := Registry("nonexistent-agent-id-for-coverage"); ok {
		t.Fatal("Registry returned true for unknown agent id")
	}

	var anyID string
	for id := range registry {
		anyID = id
		break
	}
	if anyID == "" {
		t.Fatal("embedded registry snapshot is empty")
	}
	first, ok := Registry(anyID)
	if !ok {
		t.Fatalf("Registry(%q) returned false", anyID)
	}
	origLen := len(first.Linux)
	clear(first.Linux)
	second, ok := Registry(anyID)
	if !ok || len(second.Linux) != origLen {
		t.Fatalf("mutating Registry copy affected subsequent lookup: len=%d, want %d", len(second.Linux), origLen)
	}
}
