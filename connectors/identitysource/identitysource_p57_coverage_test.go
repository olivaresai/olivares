// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package identitysource

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPrincipalTypeValidP57(t *testing.T) {
	for _, valid := range []PrincipalType{PrincipalUnknown, PrincipalHuman, PrincipalNHI} {
		if !valid.Valid() {
			t.Errorf("PrincipalType(%q).Valid() = false, want true", valid)
		}
	}
	for _, invalid := range []PrincipalType{"", "HUMAN", "bot", "service_account"} {
		if invalid.Valid() {
			t.Errorf("PrincipalType(%q).Valid() = true, want false", invalid)
		}
	}
}

func TestGraphFindIdentityP57(t *testing.T) {
	var empty Graph
	if _, ok := empty.FindIdentity("id-1"); ok {
		t.Fatal("empty graph should not find any identity")
	}

	g := Graph{
		Source: SourceEntraAgent,
		Identities: []Identity{
			{
				Ref:         "sp-100",
				Type:        PrincipalNHI,
				Kind:        KindAgentIdentity,
				DisplayName: "billing-agent",
				Source:      SourceEntraAgent,
				Disabled:    true,
				Attributes:  map[string]string{"tenant": "corp"},
			},
			{
				Ref:         "user-200",
				Type:        PrincipalHuman,
				Kind:        "user",
				DisplayName: "alice",
				Source:      SourceEntra,
			},
		},
		CapturedAt:              time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC),
		DeferredAgentIdentities: 2,
	}

	id, ok := g.FindIdentity("sp-100")
	if !ok {
		t.Fatal("FindIdentity(sp-100) = false, want true")
	}
	if id.Kind != KindAgentIdentity || !id.Disabled || id.Attributes["tenant"] != "corp" {
		t.Fatalf("unexpected identity: %+v", id)
	}
	if _, ok := g.FindIdentity("SP-100"); ok {
		t.Fatal("FindIdentity should be exact/case-sensitive")
	}
	if _, ok := g.FindIdentity("missing"); ok {
		t.Fatal("FindIdentity(missing) should return false")
	}
}

func TestFindCapabilityMatchingP57(t *testing.T) {
	if _, ok := FindCapability(nil, OpDisable, "api_key"); ok {
		t.Fatal("empty capabilities should not match")
	}

	caps := []ActuatorCapability{
		{Op: OpDisable, TargetKind: "api_key", Detail: "disables api key"},
		{Op: OpDisable, TargetKind: "", Detail: "disables any"},
		{Op: OpRotate, TargetKind: "vault_entity", Detail: "rotates approle", RequiresTargetRef: true},
	}

	got, ok := FindCapability(caps, OpDisable, "api_key")
	if !ok || got.Detail != "disables api key" {
		t.Fatalf("specific match = (%+v, %v)", got, ok)
	}

	got, ok = FindCapability(caps, OpDisable, "service_account")
	if !ok || got.Detail != "disables any" {
		t.Fatalf("wildcard match = (%+v, %v)", got, ok)
	}

	got, ok = FindCapability(caps, OpRotate, "vault_entity")
	if !ok || !got.RequiresTargetRef {
		t.Fatalf("rotate match = (%+v, %v)", got, ok)
	}

	if _, ok := FindCapability(caps, OpRotate, "api_key"); ok {
		t.Fatal("OpRotate for api_key should not match vault_entity-only capability")
	}
	if _, ok := FindCapability(caps, OpFinalize, "api_key"); ok {
		t.Fatal("undeclared OpFinalize should not match")
	}
}

func TestScrubCredentialsEdgeCasesP57(t *testing.T) {
	orig := "upstream 401 unauthorized: request rejected"
	got, removed := ScrubCredentials(orig, "", "unused-token-12345")
	if removed || got != orig {
		t.Fatalf("no-match scrub = (%q, %v), want unchanged", got, removed)
	}

	// Short credential (< 8 chars) is still scrubbed everywhere.
	got, removed = ScrubCredentials("token root rejected; retry root failed", "", "root")
	if !removed {
		t.Fatal("expected short credential to be scrubbed")
	}
	if strings.Contains(got, "root") {
		t.Fatalf("short credential leaked: %q", got)
	}
	if strings.Count(got, removedCredentialMarker) != 2 {
		t.Fatalf("expected 2 replacement markers, got %q", got)
	}

	// Multiple credentials scrubbed in one pass.
	got, removed = ScrubCredentials("err: tokA-12345678 and tokB-87654321", "tokA-12345678", "tokB-87654321")
	if !removed || strings.Contains(got, "tokA-12345678") || strings.Contains(got, "tokB-87654321") {
		t.Fatalf("multi-cred scrub failed: %q (removed=%v)", got, removed)
	}
}

func TestRejectEchoedSecretBoundariesP57(t *testing.T) {
	if err := RejectEchoedSecret("", "root", "long-token-value"); err != nil {
		t.Fatalf("empty secret should return nil, got %v", err)
	}
	if err := RejectEchoedSecret("fresh-secret-value", "", "different-token-value"); err != nil {
		t.Fatalf("independent secret should return nil, got %v", err)
	}

	// Below minSentCredentialLen (7 chars): exact match rejected, substring allowed.
	short7 := "1234567"
	if err := RejectEchoedSecret(short7, short7); !errors.Is(err, ErrCredentialEcho) {
		t.Fatalf("exact 7-char match err = %v, want ErrCredentialEcho", err)
	} else if strings.Contains(err.Error(), short7) {
		t.Fatalf("error leaked credential: %v", err)
	}
	if err := RejectEchoedSecret("prefix-"+short7+"-suffix", short7); err != nil {
		t.Fatalf("7-char substring should not trigger echo guard, got %v", err)
	}

	// At minSentCredentialLen (8 chars): both exact and substring rejected without leaking value.
	exact8 := "12345678"
	if err := RejectEchoedSecret("minted-"+exact8+"-end", "", exact8); !errors.Is(err, ErrCredentialEcho) {
		t.Fatalf("8-char substring err = %v, want ErrCredentialEcho", err)
	} else if strings.Contains(err.Error(), exact8) {
		t.Fatalf("error leaked 8-char credential: %v", err)
	}
}
