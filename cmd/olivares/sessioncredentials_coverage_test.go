// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

type sessionCredentialVaultStub struct {
	openCalled  bool
	lastTenant  model.TenantID
	lastLocator string
	payload     []byte
	err         error
}

func (v *sessionCredentialVaultStub) Seal(context.Context, auth.Principal, model.TenantID, string, []byte) (string, error) {
	return "", nil
}

func (v *sessionCredentialVaultStub) Open(_ context.Context, tenant model.TenantID, locator string) ([]byte, error) {
	v.openCalled = true
	v.lastTenant = tenant
	v.lastLocator = locator
	if v.err != nil {
		return nil, v.err
	}
	return append([]byte(nil), v.payload...), nil
}

func (v *sessionCredentialVaultStub) Revoke(context.Context, auth.Principal, model.TenantID, string) error {
	return nil
}

func TestNewSessionCredentialDepsFieldsCoverage(t *testing.T) {
	tenant := model.TenantID("tenant-cred-1")
	vaultErr := errors.New("vault sealed")

	tests := []struct {
		name          string
		dataDir       string
		vault         *sessionCredentialVaultStub
		credName      string
		wantCalled    bool
		wantLocator   string
		wantPayload   []byte
		wantErrSubstr string
		wantErrIs     error
	}{
		{
			name:          "nil vault refused",
			dataDir:       "/var/lib/olivares",
			vault:         nil,
			credName:      "github-token",
			wantErrSubstr: "no sealed vault is wired",
		},
		{
			name:          "empty credential name refused",
			dataDir:       "/var/lib/olivares",
			vault:         &sessionCredentialVaultStub{},
			credName:      "",
			wantErrSubstr: "not a credential name",
		},
		{
			name:          "dot credential name refused",
			dataDir:       "/var/lib/olivares",
			vault:         &sessionCredentialVaultStub{},
			credName:      ".",
			wantErrSubstr: "not a credential name",
		},
		{
			name:          "dotdot credential name refused",
			dataDir:       "/var/lib/olivares",
			vault:         &sessionCredentialVaultStub{},
			credName:      "..",
			wantErrSubstr: "not a credential name",
		},
		{
			name:          "slash in credential name refused",
			dataDir:       "/var/lib/olivares",
			vault:         &sessionCredentialVaultStub{},
			credName:      "env/OPENAI_API_KEY",
			wantErrSubstr: "not a credential name",
		},
		{
			name:          "backslash in credential name refused",
			dataDir:       "/var/lib/olivares",
			vault:         &sessionCredentialVaultStub{},
			credName:      `nested\cred`,
			wantErrSubstr: "not a credential name",
		},
		{
			name:        "valid credential opens credential namespace",
			dataDir:     "/var/lib/olivares/data",
			vault:       &sessionCredentialVaultStub{payload: []byte(`{"token":"abc"}`)},
			credName:    "github-app",
			wantCalled:  true,
			wantLocator: credentialSecretPrefix + "github-app",
			wantPayload: []byte(`{"token":"abc"}`),
		},
		{
			name:        "vault error propagated",
			dataDir:     "/var/lib/olivares/data",
			vault:       &sessionCredentialVaultStub{err: vaultErr},
			credName:    "npm-registry",
			wantCalled:  true,
			wantLocator: credentialSecretPrefix + "npm-registry",
			wantErrIs:   vaultErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var deps sessionCredentialDeps
			if tc.vault == nil {
				deps = newSessionCredentialDeps(tc.dataDir, nil)
			} else {
				deps = newSessionCredentialDeps(tc.dataDir, tc.vault)
			}
			if deps.DataDir != tc.dataDir {
				t.Fatalf("DataDir = %q, want %q", deps.DataDir, tc.dataDir)
			}
			got, err := deps.Open(context.Background(), tenant, tc.credName)
			if tc.vault != nil && tc.vault.openCalled != tc.wantCalled {
				t.Fatalf("vault.Open called = %v, want %v", tc.vault.openCalled, tc.wantCalled)
			}
			if tc.wantCalled {
				if tc.vault.lastTenant != tenant {
					t.Fatalf("lastTenant = %q, want %q", tc.vault.lastTenant, tenant)
				}
				if tc.vault.lastLocator != tc.wantLocator {
					t.Fatalf("lastLocator = %q, want %q", tc.vault.lastLocator, tc.wantLocator)
				}
			}
			if tc.wantErrIs != nil {
				if !errors.Is(err, tc.wantErrIs) {
					t.Fatalf("error = %v, want %v", err, tc.wantErrIs)
				}
				return
			}
			if tc.wantErrSubstr != "" {
				if err == nil {
					t.Fatalf("Open(%q) = %q, want error containing %q", tc.credName, string(got), tc.wantErrSubstr)
				}
				if !strings.Contains(err.Error(), tc.wantErrSubstr) {
					t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErrSubstr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !bytes.Equal(got, tc.wantPayload) {
				t.Fatalf("payload = %q, want %q", string(got), string(tc.wantPayload))
			}
		})
	}
}
