// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A secret shorter than 8 characters cannot be told from ordinary text, so it can be masked
// out of nothing: a new value that short is refused when it is stored, with a named reason,
// for the secrets an agent, a connection or the deployment uses (env/, connection/, the
// global scope). A personal vault item is a document: its short fields are counted by the
// backup instead. A short value stored before stays readable and removable.
func TestASecretShorterThanEightCharactersIsRefusedWhenItIsStored(t *testing.T) {
	st := testStore(t)
	s := auth.NewSecretStore(st, secretTestSealer{})
	ctx := context.Background()
	admin := adminActor()
	acme := provisionTenant(t, st, "short-acme")
	for _, c := range []struct {
		scope model.TenantID
		name  string
	}{{acme, "env/deploy"}, {acme, "connection/tickets/token"}, {auth.GlobalSecretScope, "source/tickets/token"}} {
		_, err := s.Put(ctx, admin, c.scope, c.name, "abc1234", "")
		if err == nil || !strings.Contains(err.Error(), "at least 8 characters") {
			t.Fatalf("storing a 7-character %s = %v, want it refused with the reason", c.name, err)
		}
		if _, err := s.Put(ctx, admin, c.scope, c.name, "abc12345", ""); err != nil {
			t.Fatalf("storing an 8-character %s: %v", c.name, err)
		}
	}
	vault := auth.PersonalVaultPrefix + admin.UserID.String() + "/bank"
	if _, err := s.PutVault(ctx, admin, acme, vault, auth.VaultItem{Type: auth.VaultLogin, Username: "ana", Password: "pin42"}, ""); err != nil {
		t.Fatalf("a vault item with short fields is refused: %v", err)
	}

	// A short value stored before the rule: still readable and removable.
	legacy := "env/legacy"
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		sealed, err := secretTestSealer{}.Seal(ctx, acme, []byte("old42"))
		if err != nil {
			return err
		}
		_, err = as.Secrets().Create(ctx, model.SecretEntry{Scope: acme, Name: legacy, ValueSealed: sealed})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Reveal(ctx, admin, acme, legacy); err != nil || string(got) != "old42" {
		t.Fatalf("a short value stored before is not readable: %q, %v", got, err)
	}
	if err := s.Delete(ctx, admin, acme, legacy); err != nil {
		t.Fatalf("a short value stored before is not removable: %v", err)
	}
}

// Every stored secret kind but a person's vault item refuses a new value shorter than 8 bytes:
// the kinds measured from the writers that store them, in the global scope and in an
// organization, and a name no writer of the product uses.
func TestEverySecretKindButTheVaultRefusesAShortValue(t *testing.T) {
	st := testStore(t)
	s := auth.NewSecretStore(st, secretTestSealer{})
	ctx := context.Background()
	admin := adminActor()
	acme := provisionTenant(t, st, "kinds-acme")
	// Only the certificate worker writes a DNS credential; anyone else is refused before the
	// value is read.
	worker, err := auth.NewSystemOperator("server/acme", "renew the server certificate")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		kind  string
		scope model.TenantID
		name  string
	}{
		{"a connector's credential", auth.GlobalSecretScope, "source/tickets/token"},
		{"a notification destination's secret", auth.GlobalSecretScope, "notify/ops/webhook_url"},
		{"the ACME DNS token", auth.GlobalSecretScope, "server/acme-dns-token"},
		{"a git host's publish token", auth.GlobalSecretScope, "git-host/github/token"},
		{"a deployment secret of any name", auth.GlobalSecretScope, "anything/else"},
		{"an agents' secret", acme, "env/deploy"},
		{"a managed credential", acme, "credential/aws-prod"},
		{"an MCP credential handle", acme, "mcp/tickets"},
		{"a connection's credential", acme, "connection/tickets/token"},
		{"a workspace connector's secret", acme, "ws/ab12/cd34/token"},
		{"a provider's API key", acme, "sessions/provider/ppf_1"},
		{"an organization secret of any name", acme, "free-name"},
	} {
		actor := admin
		if c.name == model.ACMETokenSecret {
			actor = worker
		}
		if _, err := s.Put(ctx, actor, c.scope, c.name, "abc1234", ""); err == nil || !strings.Contains(err.Error(), "at least 8 characters") {
			t.Errorf("%s (%s): a 7-character value = %v, want it refused with the reason", c.kind, c.name, err)
		}
		if _, err := s.Put(ctx, actor, c.scope, c.name, "abc12345", ""); err != nil {
			t.Errorf("%s (%s): an 8-character value: %v", c.kind, c.name, err)
		}
	}
	vault := auth.PersonalVaultPrefix + admin.UserID.String() + "/pin"
	if _, err := s.PutVault(ctx, admin, acme, vault, auth.VaultItem{Type: auth.VaultLogin, Password: "pin42"}, ""); err != nil {
		t.Fatalf("a vault item with a short password is refused: %v", err)
	}
}

// What a backup masks of a vault item: every line of its note of 8 characters or more, its
// authenticator seed in lowercase and grouped by spaces as well as in capitals, and the
// user name and password a website link carries (an item stored before links were refused
// them); a bare website is not a secret.
func TestABackupMasksEveryFormAVaultItemCanBePrintedIn(t *testing.T) {
	st := testStore(t)
	s := auth.NewSecretStore(st, secretTestSealer{})
	ctx := context.Background()
	admin := adminActor()
	acme := provisionTenant(t, st, "forms-acme")
	base := auth.PersonalVaultPrefix + admin.UserID.String() + "/"
	if _, err := s.PutVault(ctx, admin, acme, base+"codes", auth.VaultItem{Type: auth.VaultNote,
		Note: "recovery codes\nRECOVERY-CODE-1111\nshort\nRECOVERY-CODE-2222"}, ""); err != nil {
		t.Fatal(err)
	}
	const seed = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
	if _, err := s.PutVault(ctx, admin, acme, base+"otp", auth.VaultItem{Type: auth.VaultTOTP, TOTP: seed}, ""); err != nil {
		t.Fatal(err)
	}
	// An item stored before a link with a user name and password was refused.
	legacy := `{"type":"login","username":"ana.lopez","password":"LinkPassword-77","url":"https://ana.lopez:LinkPassword-77@intranet.example/login"}`
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		sealed, err := secretTestSealer{}.Seal(ctx, acme, []byte(legacy))
		if err != nil {
			return err
		}
		_, err = as.Secrets().Create(ctx, model.SecretEntry{Scope: acme, Name: base + "intranet", ValueSealed: sealed})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	handed := map[string]bool{}
	if _, err := auth.OpenEveryStoredValue(ctx, st, secretTestSealer{}, func(v []byte) { handed[string(v)] = true }); err != nil {
		t.Fatal(err)
	}
	grouped := "JBSW Y3DP EHPK 3PXP JBSW Y3DP EHPK 3PXP"
	for _, want := range []string{"RECOVERY-CODE-1111", "RECOVERY-CODE-2222", "recovery codes", strings.ToLower(seed), grouped, strings.ToLower(grouped),
		"ana.lopez:LinkPassword-77"} {
		if !handed[want] {
			t.Errorf("the backup is not handed %q to mask", want)
		}
	}
	for _, not := range []string{"short", "https://intranet.example/login"} {
		if handed[not] {
			t.Errorf("the backup is handed %q, which is not a secret of the item", not)
		}
	}
}
