// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// The registered client with its secret authenticates; nothing else does, and every refusal
// is the bare ErrEMAInvalidClient, which carries no presented text.
func TestEMAClientSecretsAuthenticatesOnlyTheRegisteredSecret(t *testing.T) {
	clients, err := auth.NewEMAClientSecrets(map[string]string{"client-abc": "s3cret-client-password"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := clients.AuthenticateClient(ctx, "client-abc", "s3cret-client-password"); err != nil {
		t.Fatalf("the registered secret was refused: %v", err)
	}
	for name, c := range map[string][2]string{
		"a wrong secret":                {"client-abc", "not-the-secret"},
		"a longer secret":               {"client-abc", "s3cret-client-password-and-more"},
		"an empty secret":               {"client-abc", ""},
		"an unknown id":                 {"client-xyz", "s3cret-client-password"},
		"an unknown id, dummy's secret": {"client-xyz", "olivares.constant-time.dummy.secret"},
	} {
		if err := clients.AuthenticateClient(ctx, c[0], c[1]); err != auth.ErrEMAInvalidClient {
			t.Errorf("%s: err = %v, want exactly ErrEMAInvalidClient", name, err)
		}
	}
}

// An unknown id and a known id with a wrong secret take the same path: one SHA-256 and one
// constant-time compare (SecretMatches) against a digest of the same length, the unknown id's
// being a dummy. The answer is the same error value, so neither the result nor its text
// tells a registered id from an unknown one.
func TestEMAClientSecretsAnswersAnUnknownIdAsAWrongSecret(t *testing.T) {
	clients, err := auth.NewEMAClientSecrets(map[string]string{"client-abc": "s3cret-client-password"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	unknown := clients.AuthenticateClient(ctx, "client-xyz", "guess")
	wrong := clients.AuthenticateClient(ctx, "client-abc", "guess")
	if unknown == nil || unknown != wrong || unknown.Error() != wrong.Error() {
		t.Errorf("unknown id: %v; wrong secret: %v; want the same refusal", unknown, wrong)
	}
}

// The authenticator keeps each secret's digest only, and refuses to register an empty id or
// secret.
func TestEMAClientSecretsKeepsNoSecret(t *testing.T) {
	clients, err := auth.NewEMAClientSecrets(map[string]string{"client-abc": "s3cret-client-password"})
	if err != nil {
		t.Fatal(err)
	}
	if dump := fmt.Sprintf("%+v %#v", clients, clients); strings.Contains(dump, "s3cret-client-password") {
		t.Errorf("the authenticator holds the plaintext secret: %s", dump)
	}
	for _, bad := range []map[string]string{{"": "s3cret"}, {"client-abc": ""}} {
		if _, err := auth.NewEMAClientSecrets(bad); err == nil {
			t.Errorf("NewEMAClientSecrets(%v) registered an empty id or secret", bad)
		}
	}
}
