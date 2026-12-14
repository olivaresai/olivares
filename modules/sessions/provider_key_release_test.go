// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// hookedVault is the fake vault with a step run inside Open, after the value is read, and the
// use each Open was asked for.
type hookedVault struct {
	*fakeVault
	during func()
	uses   []auth.SecretUse
}

func (v *hookedVault) Open(ctx context.Context, tenant model.TenantID, locator string) ([]byte, error) {
	v.uses = append(v.uses, auth.SecretUseFrom(ctx, ""))
	value, err := v.fakeVault.Open(ctx, tenant, locator)
	if v.during != nil {
		v.during()
	}
	return value, err
}

func keyReleaseHarness(t *testing.T) (*Module, model.TenantID, *hookedVault) {
	t.Helper()
	vault := &hookedVault{fakeVault: newFakeVault()}
	m, _, tenant, _, _ := providerHarness(t, WithProviderSecretVault(vault))
	return m, tenant, vault
}

// The key opens, for the one person who may use the record, with the record's own endpoint
// and credential header, and its use is recorded as the engine's for that person.
func TestOpenProviderKeyReleasesTheKeyWithItsEndpoint(t *testing.T) {
	m, tenant, vault := keyReleaseHarness(t)
	for _, tc := range []struct {
		name     string
		in       CreateProviderRecordInput
		endpoint string
		auth     modelprovider.AuthScheme
	}{
		{"anthropic", anthropicInput("Anthropic"), "https://api.anthropic.com", modelprovider.AuthAnthropicKey},
		{"openai", CreateProviderRecordInput{Kind: ProviderKindOpenAI, DisplayName: "OpenAI", APIKey: testProviderKey}, "https://api.openai.com/v1", modelprovider.AuthBearer},
		{"preset on the Anthropic format", CreateProviderRecordInput{Kind: ProviderKindAnthropic, Service: "deepseek-anthropic", DisplayName: "DeepSeek (Claude Code)", APIKey: testProviderKey}, modelprovider.DeepSeekBaseURL + "/anthropic", modelprovider.AuthBearer},
	} {
		rec := ownRecord(t, m, tenant, tc.in)
		vault.uses = nil
		use, err := m.OpenProviderKey(context.Background(), ProviderKeyRequest{Tenant: tenant, Principal: keyHolder, Ref: rec.Ref})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		want, _ := recordEndpoint(rec)
		if use.Key() != testProviderKey || use.Endpoint != want || !strings.HasPrefix(use.Endpoint, tc.endpoint) || use.Auth != tc.auth || use.Kind != rec.Kind {
			t.Errorf("%s: released %+v (endpoint %q), want %q under %q", tc.name, use, use.Endpoint, tc.endpoint, tc.auth)
		}
		if len(vault.uses) != 1 || vault.uses[0].Kind != auth.SecretUseEngine || vault.uses[0].Person != keyHolder.UserID || vault.uses[0].Via != rec.Ref {
			t.Errorf("%s: recorded use %+v, want the engine's for the person, through the record", tc.name, vault.uses)
		}
		use.Clear()
	}
}

// A local model server registered without a key is used without one: nothing is opened.
func TestOpenProviderKeyOnAKeylessLocalServerOpensNothing(t *testing.T) {
	m, tenant, vault := keyReleaseHarness(t)
	rec := ownRecord(t, m, tenant, CreateProviderRecordInput{Kind: ProviderKindOpenAICompatible, DisplayName: "vLLM", BaseURL: "http://127.0.0.1:8000/v1"})
	use, err := m.OpenProviderKey(context.Background(), ProviderKeyRequest{Tenant: tenant, Principal: keyHolder, Ref: rec.Ref})
	if err != nil || use.Key() != "" || use.Endpoint != "http://127.0.0.1:8000/v1" || len(vault.uses) != 0 {
		t.Fatalf("keyless local = %+v, %v, opens %d", use, err, len(vault.uses))
	}
}

// Each condition refuses on its own, and no refusal opens the vault.
func TestOpenProviderKeyRefusals(t *testing.T) {
	ctx := context.Background()
	stranger := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	notInEdition := errors.New("not in this edition")
	for _, tc := range []struct {
		name    string
		prepare func(m *Module, tenant model.TenantID, rec ProviderRecord, vault *hookedVault) ProviderKeyRequest
		want    error
	}{
		{"no edition answer", func(m *Module, tenant model.TenantID, rec ProviderRecord, _ *hookedVault) ProviderKeyRequest {
			m.rt.ProviderInference = nil
			return ProviderKeyRequest{Tenant: tenant, Principal: keyHolder, Ref: rec.Ref}
		}, ErrProviderInferenceNotInEdition},
		{"the edition refuses", func(m *Module, tenant model.TenantID, rec ProviderRecord, _ *hookedVault) ProviderKeyRequest {
			m.rt.ProviderInference = func() error { return notInEdition }
			return ProviderKeyRequest{Tenant: tenant, Principal: keyHolder, Ref: rec.Ref}
		}, notInEdition},
		{"no such record", func(_ *Module, tenant model.TenantID, _ ProviderRecord, _ *hookedVault) ProviderKeyRequest {
			return ProviderKeyRequest{Tenant: tenant, Principal: keyHolder, Ref: "prv_00000000000000000000000000"}
		}, ErrProviderRecordNotFound},
		{"another tenant", func(_ *Module, _ model.TenantID, rec ProviderRecord, _ *hookedVault) ProviderKeyRequest {
			return ProviderKeyRequest{Tenant: model.NewTenantID(), Principal: keyHolder, Ref: rec.Ref}
		}, nil},
		{"a person who may not use it is told it does not exist", func(_ *Module, tenant model.TenantID, rec ProviderRecord, _ *hookedVault) ProviderKeyRequest {
			return ProviderKeyRequest{Tenant: tenant, Principal: stranger, Ref: rec.Ref}
		}, ErrProviderRecordNotFound},
		{"disabled", func(m *Module, tenant model.TenantID, rec ProviderRecord, _ *hookedVault) ProviderKeyRequest {
			state := ProviderRecordDisabled
			if _, err := m.PatchProviderRecord(ctx, tenant, rec.Ref, ProviderRecordPatch{State: &state, Actor: keyHolder}); err != nil {
				t.Fatal(err)
			}
			return ProviderKeyRequest{Tenant: tenant, Principal: keyHolder, Ref: rec.Ref}
		}, ErrProviderRecordDisabled},
		{"revoked", func(m *Module, tenant model.TenantID, rec ProviderRecord, _ *hookedVault) ProviderKeyRequest {
			if _, err := m.RevokeProviderRecord(ctx, keyHolder, tenant, rec.Ref); err != nil {
				t.Fatal(err)
			}
			return ProviderKeyRequest{Tenant: tenant, Principal: keyHolder, Ref: rec.Ref}
		}, ErrProviderRecordRevoked},
		{"a pin the record no longer holds", func(m *Module, tenant model.TenantID, rec ProviderRecord, _ *hookedVault) ProviderKeyRequest {
			key := "sk-rotated-fixture-key-0003"
			if _, err := m.PatchProviderRecord(ctx, tenant, rec.Ref, ProviderRecordPatch{APIKey: &key, Actor: keyHolder}); err != nil {
				t.Fatal(err)
			}
			return ProviderKeyRequest{Tenant: tenant, Principal: keyHolder, Ref: rec.Ref, Version: rec.Version}
		}, ErrProviderRecordChanged},
		{"no vault on this node", func(m *Module, tenant model.TenantID, rec ProviderRecord, _ *hookedVault) ProviderKeyRequest {
			m.rt.ProviderVault = nil
			return ProviderKeyRequest{Tenant: tenant, Principal: keyHolder, Ref: rec.Ref}
		}, ErrNoProviderVault},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, tenant, vault := keyReleaseHarness(t)
			rec := ownRecord(t, m, tenant, anthropicInput("Anthropic"))
			req := tc.prepare(m, tenant, rec, vault)
			vault.uses = nil
			use, err := m.OpenProviderKey(ctx, req)
			if err == nil || use.Key() != "" {
				t.Fatalf("released %+v", use)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("refusal = %v, want %v", err, tc.want)
			}
			if len(vault.uses) != 0 {
				t.Errorf("the vault was opened %d times for a refused release", len(vault.uses))
			}
			if strings.Contains(err.Error(), testProviderKey) {
				t.Errorf("the refusal quotes the key: %v", err)
			}
		})
	}
}

// A key rotated, a record disabled or re-pointed while the vault opened it is refused and
// the opened value is not released.
func TestOpenProviderKeyRefusesARecordChangedWhileItOpened(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(m *Module, tenant model.TenantID, ref string) error{
		"rotated": func(m *Module, tenant model.TenantID, ref string) error {
			key := "sk-rotated-fixture-key-0004"
			_, err := m.PatchProviderRecord(ctx, tenant, ref, ProviderRecordPatch{APIKey: &key, Actor: keyHolder})
			return err
		},
		"disabled": func(m *Module, tenant model.TenantID, ref string) error {
			state := ProviderRecordDisabled
			_, err := m.PatchProviderRecord(ctx, tenant, ref, ProviderRecordPatch{State: &state, Actor: keyHolder})
			return err
		},
		"re-pointed": func(m *Module, tenant model.TenantID, ref string) error {
			other := "https://gateway.example.com"
			_, err := m.PatchProviderRecord(ctx, tenant, ref, ProviderRecordPatch{BaseURL: &other, Actor: keyHolder})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, tenant, vault := keyReleaseHarness(t)
			rec := ownRecord(t, m, tenant, anthropicInput("Anthropic"))
			vault.during = func() {
				vault.during = nil
				if err := change(m, tenant, rec.Ref); err != nil {
					t.Error(err)
				}
			}
			use, err := m.OpenProviderKey(ctx, ProviderKeyRequest{Tenant: tenant, Principal: keyHolder, Ref: rec.Ref})
			if !errors.Is(err, ErrProviderRecordChanged) || use.Key() != "" {
				t.Fatalf("%s while opening = %+v, %v, want ErrProviderRecordChanged and no key", name, use, err)
			}
		})
	}
}
