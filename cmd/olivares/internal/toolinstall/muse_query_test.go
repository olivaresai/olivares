// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"testing"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// Muse Code's build in the ACP Registry is downloaded from a URL with a query
// (?channel=muse&version=…&file=…). The plan refused it ("must not carry a query"), so Muse
// Code could not be installed at all. A package URL may carry a query only when an exact
// digest binds its bytes; never a fragment, and no other URL of the plan.
func TestPackageURLMayCarryAQueryOnlyWhenADigestBindsIt(t *testing.T) {
	const muse = "https://lookaside.facebook.com/lookaside/muse/download/?channel=muse&version=1.4.24-R9131.1&file=muse-x86-linux"
	source := func(pkg string) SourcePolicyV2 {
		return SourcePolicyV2{Kind: SourceOfficial, Pointer: URLRef{State: URLStateAbsent}, Checksums: URLRef{State: URLStateAbsent},
			Package: URLRef{State: URLStatePresent, URL: pkg}, Proofs: []ProofLocator{}, AllowedOrigins: []string{"https://lookaside.facebook.com"},
			Redirects: RedirectPolicyV2{AllowedOrigins: []string{}}}
	}
	if err := source(muse).validate(true); err != nil {
		t.Fatalf("a digest-bound package URL with a query: %v", err)
	}
	if err := source(muse).validate(false); KindOf(err) != KindInvalidRequest {
		t.Fatalf("a package URL with a query and no digest binding it: %v, want refused", err)
	}
	if err := source("https://lookaside.facebook.com/muse#frag").validate(true); KindOf(err) != KindInvalidRequest {
		t.Fatalf("a package URL with a fragment: %v, want refused", err)
	}
	withQueryPointer := source(muse)
	withQueryPointer.Pointer = URLRef{State: URLStatePresent, URL: muse}
	if err := withQueryPointer.validate(true); KindOf(err) != KindInvalidRequest {
		t.Fatalf("a pointer URL with a query: %v, want refused", err)
	}
}

// The snapshot's Muse Code builds resolve to a plan that validates: the query of their
// download URL is accepted because the registry's SHA-256 binds the bytes.
func TestMuseCodeRegistryPlanValidates(t *testing.T) {
	facts, ok := driverfacts.Lookup("muse-code")
	if !ok {
		t.Skip("this build has no Muse Code row")
	}
	entry, ok := driverfacts.Registry(facts.Registry)
	if !ok {
		t.Fatal("the registry snapshot has no Muse Code")
	}
	r := NewRegistryArchive("muse-code", nil)
	for vendor, arch := range map[string]string{"linux-x86_64": "amd64", "linux-aarch64": "arm64"} {
		if _, ok := entry.Linux[vendor]; !ok {
			continue
		}
		plan, _, err := r.ResolveV2(t.Context(), RequestV2{Driver: "muse-code", Version: ChannelLatest, Platform: PlatformV2{OS: "linux", Arch: arch}, DestRoot: t.TempDir()})
		if err != nil {
			t.Fatalf("%s: %v", vendor, err)
		}
		if err := plan.validate(); err != nil {
			t.Fatalf("%s plan: %v", vendor, err)
		}
	}
}
