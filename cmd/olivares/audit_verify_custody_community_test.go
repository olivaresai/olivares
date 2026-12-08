// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !enterprise

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// Community verification only reads, and it refuses every Business custody source with
// the edition exit code before it opens a store or reads a key: a CMEK source, the BYOK
// and HYOK assertions, and the off-box signer. The refusal names Business, and the data
// directory is not created (security gate). Without --tenant, when verify looks for the
// installation's only organization, the refusal is the same one (exit 9), never «tenant
// required».
func TestCommunityAuditVerifyRefusesBusinessCustodyWithEditionExit(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"cmek custody", map[string]string{envKeyCustody: "cmek"}},
		{"cmek wrapped audit key", map[string]string{envAuditWrapped: "audit-key.wrapped"}},
		{"byok assertion", map[string]string{envKeyCustody: "byok"}},
		{"hyok assertion", map[string]string{envLedgerCustody: "hyok"}},
		{"off-box signer", map[string]string{envLedgerSigner: "aws-kms"}},
	} {
		for _, tenant := range [][]string{{"--tenant", "00000000-0000-0000-0000-000000000001"}, nil} {
			name := tc.name
			if tenant == nil {
				name += " without --tenant"
			}
			t.Run(name, func(t *testing.T) {
				asEdition(t, "community")
				clearOlivaresEnv(t)
				for key, value := range tc.env {
					t.Setenv(key, value)
				}
				dir := filepath.Join(t.TempDir(), "absent")
				_, _, err := execRootOwnProcess(t, append([]string{"audit", "verify", "--data-dir", dir}, tenant...)...)
				if err == nil || exitcode.From(err) != exitcode.Edition || !strings.Contains(err.Error(), "Business") {
					t.Fatalf("audit verify = %v (exit %d), want a Business refusal, exit %d", err, exitcode.From(err), exitcode.Edition)
				}
				if _, serr := os.Stat(dir); !os.IsNotExist(serr) {
					t.Fatalf("the refused verification touched the data directory: %v", serr)
				}
			})
		}
	}
}

// The tree evidence stays Business in Community: exit 9, and the message names Business.
func TestCommunityAuditTreeRefusalNamesBusiness(t *testing.T) {
	asEdition(t, "community")
	clearOlivaresEnv(t)
	for _, verb := range []string{"verify", "prove"} {
		_, _, err := execRootOwnProcess(t, "audit", "tree", verb, "--data-dir", filepath.Join(t.TempDir(), "absent"), "--tenant", "00000000-0000-0000-0000-000000000001")
		if err == nil || exitcode.From(err) != exitcode.Edition || !strings.Contains(err.Error(), "Business") {
			t.Errorf("audit tree %s = %v (exit %d), want a Business refusal, exit %d", verb, err, exitcode.From(err), exitcode.Edition)
		}
	}
}
