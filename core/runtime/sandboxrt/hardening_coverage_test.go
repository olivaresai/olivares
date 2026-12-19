// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sandboxrt

import (
	"encoding/json"
	"slices"
	"sort"
	"testing"
)

func TestHardenedProfileDefaultsCoverage(t *testing.T) {
	p := HardenedProfile()
	if !p.ReadonlyRoot || !p.DropAllCaps || !p.NoNewPrivileges || !p.NoNetwork {
		t.Fatalf("expected all boolean hardening flags true: %+v", p)
	}
	if !slices.Equal(p.TmpfsMounts, []string{"/tmp"}) || p.TmpfsBytes != defaultTmpfsBytes {
		t.Fatalf("unexpected tmpfs settings: mounts=%v bytes=%d", p.TmpfsMounts, p.TmpfsBytes)
	}
	if p.Seccomp != seccompBaseline {
		t.Fatalf("Seccomp = %q, want %q", p.Seccomp, seccompBaseline)
	}
	if p.UID == 0 || p.GID == 0 || p.UID != defaultNonRootUID || p.GID != defaultNonRootGID {
		t.Fatalf("expected non-root UID/GID %d/%d, got %d/%d", defaultNonRootUID, defaultNonRootGID, p.UID, p.GID)
	}
	if p.PidsLimit != defaultPidsLimit || p.MemoryBytes != defaultMemoryBytes {
		t.Fatalf("unexpected resource limits: pids=%d mem=%d", p.PidsLimit, p.MemoryBytes)
	}
}

func TestBuildSeccompCoverage(t *testing.T) {
	sc := buildSeccomp()
	if sc.DefaultAction != "SCMP_ACT_ERRNO" {
		t.Fatalf("DefaultAction = %q, want SCMP_ACT_ERRNO", sc.DefaultAction)
	}
	if !slices.Equal(sc.Architectures, []string{"SCMP_ARCH_X86_64", "SCMP_ARCH_AARCH64"}) {
		t.Fatalf("unexpected architectures: %v", sc.Architectures)
	}
	if len(sc.Syscalls) != 2 {
		t.Fatalf("expected 2 syscall rules, got %d", len(sc.Syscalls))
	}
	allow := sc.Syscalls[0]
	if allow.Action != "SCMP_ACT_ALLOW" || !sort.StringsAreSorted(allow.Names) {
		t.Fatalf("allowlist rule must be sorted SCMP_ACT_ALLOW: action=%q len=%d", allow.Action, len(allow.Names))
	}
	for _, dangerous := range []string{"ptrace", "mount", "bpf", "kexec_load", "init_module", "reboot"} {
		if slices.Contains(allow.Names, dangerous) {
			t.Fatalf("dangerous syscall %q must not be in allowlist", dangerous)
		}
	}
	cloneRule := sc.Syscalls[1]
	if !slices.Equal(cloneRule.Names, []string{"clone"}) || cloneRule.Action != "SCMP_ACT_ALLOW" || len(cloneRule.Args) != 1 {
		t.Fatalf("unexpected clone rule: %+v", cloneRule)
	}
	if cloneRule.Args[0].Op != "SCMP_CMP_MASKED_EQ" {
		t.Fatalf("unexpected clone arg op: %+v", cloneRule.Args[0])
	}
}

func TestProxyEnvCoverage(t *testing.T) {
	if got := proxyEnv(""); got != nil {
		t.Fatalf("proxyEnv(\"\") = %v, want nil", got)
	}
	env := proxyEnv("127.0.0.1:8080")
	want := []string{
		"HTTP_PROXY=http://127.0.0.1:8080",
		"http_proxy=http://127.0.0.1:8080",
		"HTTPS_PROXY=http://127.0.0.1:8080",
		"https_proxy=http://127.0.0.1:8080",
		"NO_PROXY=",
		"no_proxy=",
	}
	if !slices.Equal(env, want) {
		t.Fatalf("proxyEnv = %v, want %v", env, want)
	}
}

func TestBuildOCISpecCoverage(t *testing.T) {
	extra := ociMount{Destination: "/work", Type: "bind", Source: "/host/work", Options: []string{"rbind", "ro"}}
	raw, err := buildOCISpec(HardenedProfile(), "/bundle/rootfs", []string{"/bin/tool"}, []string{"FOO=bar"}, extra)
	if err != nil {
		t.Fatalf("buildOCISpec failed: %v", err)
	}

	var spec ociSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("unmarshal OCI spec: %v", err)
	}
	if spec.OCIVersion != "1.1.0" || spec.Hostname != "sandbox" {
		t.Fatalf("unexpected version/hostname: %q / %q", spec.OCIVersion, spec.Hostname)
	}
	if !spec.Root.Readonly || spec.Root.Path != "/bundle/rootfs" {
		t.Fatalf("unexpected root: %+v", spec.Root)
	}
	if !spec.Process.NoNewPrivileges || spec.Process.User.UID != defaultNonRootUID || spec.Process.User.GID != defaultNonRootGID {
		t.Fatalf("unexpected process security: %+v", spec.Process)
	}
	caps := spec.Process.Capabilities
	if len(caps.Bounding) != 0 || len(caps.Effective) != 0 || len(caps.Inheritable) != 0 || len(caps.Permitted) != 0 || len(caps.Ambient) != 0 {
		t.Fatalf("expected all capability sets empty: %+v", caps)
	}
	hasNetNS := false
	for _, ns := range spec.Linux.Namespaces {
		if ns.Type == "network" {
			hasNetNS = true
		}
	}
	if !hasNetNS {
		t.Fatalf("expected network namespace when NoNetwork is true: %+v", spec.Linux.Namespaces)
	}
	if len(spec.Mounts) != 2 || spec.Mounts[0].Type != "tmpfs" || spec.Mounts[1].Destination != "/work" {
		t.Fatalf("unexpected mounts: %+v", spec.Mounts)
	}
	if spec.Linux.Seccomp == nil || spec.Linux.Resources == nil || spec.Linux.Resources.Memory.Limit != defaultMemoryBytes || spec.Linux.Resources.Pids.Limit != defaultPidsLimit {
		t.Fatalf("missing seccomp or resource limits: %+v", spec.Linux)
	}

	// Verify optional fields are omitted when disabled in profile.
	minimal := Profile{UID: 1000, GID: 1000}
	rawMin, err := buildOCISpec(minimal, "/r", []string{"/bin/sh"}, nil)
	if err != nil {
		t.Fatalf("buildOCISpec(minimal) failed: %v", err)
	}
	var minSpec ociSpec
	if err := json.Unmarshal(rawMin, &minSpec); err != nil {
		t.Fatalf("unmarshal minimal spec: %v", err)
	}
	for _, ns := range minSpec.Linux.Namespaces {
		if ns.Type == "network" {
			t.Fatal("unexpected network namespace when NoNetwork is false")
		}
	}
	if minSpec.Linux.Seccomp != nil || minSpec.Linux.Resources != nil {
		t.Fatalf("expected nil seccomp and resources for minimal profile: %+v", minSpec.Linux)
	}
}
