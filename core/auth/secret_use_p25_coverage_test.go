// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestWithSecretUseAndSecretUseFromP25(t *testing.T) {
	base := context.Background()

	gotDefault := SecretUseFrom(base, SecretUseMCP)
	if gotDefault.Kind != SecretUseMCP {
		t.Fatalf("SecretUseFrom(empty, SecretUseMCP).Kind = %q, want %q", gotDefault.Kind, SecretUseMCP)
	}
	if !gotDefault.Person.IsZero() || gotDefault.Session != "" || gotDefault.Via != "" {
		t.Fatalf("expected zero metadata on default SecretUse, got %+v", gotDefault)
	}

	personID := model.ID("user-p25-1")
	carried := SecretUse{
		Kind:       SecretUseSession,
		Person:     personID,
		Session:    "sess-42",
		Grant:      "grant-7",
		Department: "dept-eng",
		Via:        "mcp-docs",
	}
	ctxWithUse := WithSecretUse(base, carried)
	gotCarried := SecretUseFrom(ctxWithUse, SecretUseEngine)
	if gotCarried != carried {
		t.Fatalf("SecretUseFrom(WithSecretUse) = %+v, want %+v", gotCarried, carried)
	}

	emptyKindUse := SecretUse{Person: personID, Via: "connector-a"}
	gotFallback := SecretUseFrom(WithSecretUse(base, emptyKindUse), SecretUseConnector)
	if gotFallback.Kind != SecretUseConnector {
		t.Fatalf("expected fallback kind %q, got %q", SecretUseConnector, gotFallback.Kind)
	}
	if gotFallback.Person != personID || gotFallback.Via != "connector-a" {
		t.Fatalf("expected non-kind fields preserved, got %+v", gotFallback)
	}
}

func TestRefusalReasonMappingP25(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{name: "not_found", err: ErrSecretNotFound, want: refusedNoSecret},
		{name: "wrapped_not_found", err: fmt.Errorf("lookup: %w", ErrSecretNotFound), want: refusedNoSecret},
		{name: "no_sealer", err: ErrNoSecretSealer, want: refusedNoSealer},
		{name: "wrapped_no_sealer", err: fmt.Errorf("open: %w", ErrNoSecretSealer), want: refusedNoSealer},
		{name: "bad_name", err: ErrBadSecretName, want: refusedBadName},
		{name: "wrapped_bad_name", err: fmt.Errorf("validate: %w", ErrBadSecretName), want: refusedBadName},
		{name: "other_error_defaults", err: errors.New("decryption failed"), want: refusedDoesNotOpen},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := refusalReason(tc.err); got != tc.want {
				t.Fatalf("refusalReason(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}

func TestSecretUseDraftAttributionAndMetaP25(t *testing.T) {
	scope := model.TenantID("tenant-p25")
	target := model.ID("sec-entry-1")

	sysDraft := secretUseDraft(secretUseAction, scope, "api-key", target, SecretUse{Kind: SecretUseEngine}, "")
	if sysDraft.Actor != model.ActorSystem || sysDraft.ActorKind != model.ActorSystem {
		t.Fatalf("expected system actor, got actor=%q kind=%q", sysDraft.Actor, sysDraft.ActorKind)
	}
	if sysDraft.Action != secretUseAction || sysDraft.TargetID != target {
		t.Fatalf("unexpected action/target: %+v", sysDraft)
	}
	if sysDraft.Meta["organization"] != scope.String() || sysDraft.Meta["kind"] != string(SecretUseEngine) || sysDraft.Meta["secret"] != "api-key" {
		t.Fatalf("unexpected system meta: %+v", sysDraft.Meta)
	}
	for _, omitted := range []string{"session", "grant", "department", "via", "reason"} {
		if _, exists := sysDraft.Meta[omitted]; exists {
			t.Fatalf("expected empty key %q to be omitted from meta, got %+v", omitted, sysDraft.Meta)
		}
	}

	userUse := SecretUse{
		Kind:       SecretUseSession,
		Person:     model.ID("usr-99"),
		Session:    "sess-99",
		Grant:      "grant-99",
		Department: "dept-sec",
		Via:        "git-publish",
	}
	userDraft := secretUseDraft(secretUseRefusedAction, scope, "", target, userUse, SecretRefusedNoGrant)
	if userDraft.Actor != "user:usr-99" || userDraft.ActorKind != model.ActorUser {
		t.Fatalf("expected user actor, got actor=%q kind=%q", userDraft.Actor, userDraft.ActorKind)
	}
	if _, exists := userDraft.Meta["secret"]; exists {
		t.Fatalf("expected empty secret name to be omitted, got %+v", userDraft.Meta)
	}
	if userDraft.Meta["session"] != "sess-99" || userDraft.Meta["grant"] != "grant-99" ||
		userDraft.Meta["department"] != "dept-sec" || userDraft.Meta["via"] != "git-publish" ||
		userDraft.Meta["reason"] != SecretRefusedNoGrant {
		t.Fatalf("unexpected user meta: %+v", userDraft.Meta)
	}
}

func TestSecretStoreRecordingAndACMERefusalP25(t *testing.T) {
	store := &SecretStore{}
	if store.recording() {
		t.Fatal("expected recording() == false when recordUses is nil")
	}
	if err := store.RefuseUse(context.Background(), model.TenantID("t1"), "any", SecretUse{}, SecretRefusedNoGrant); err != nil {
		t.Fatalf("RefuseUse when not recording returned error %v, want nil", err)
	}

	enabled := false
	store.RecordUsesWhen(func() bool { return enabled })
	if store.recording() {
		t.Fatal("expected recording() == false when predicate returns false")
	}
	enabled = true
	if !store.recording() {
		t.Fatal("expected recording() == true when predicate returns true")
	}

	// Non-certificate operator cannot open ACME DNS credentials.
	regularUser := Principal{Kind: KindUser, UserID: model.ID("u1")}
	_, err := store.ResolveACMEDNSCredential(context.Background(), regularUser, "acme-dns-token")
	if !errors.Is(err, ErrBadSecretName) {
		t.Fatalf("ResolveACMEDNSCredential(non-cert-operator) err = %v, want ErrBadSecretName", err)
	}
}
