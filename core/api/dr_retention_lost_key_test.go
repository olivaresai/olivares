// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/dr"
)

// The backup due while a sealer key is lost deletes no expired bundle: one of them may hold the
// only copy of the key. Nor does one the server takes while it cannot use its store's key, which
// leaves every data tree out. With every key whole the same bundle is deleted.
func TestADueBackupKeepsExpiredBundlesWhileASealerKeyIsLost(t *testing.T) {
	due := time.Date(2026, 10, 28, 2, 1, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		left    []dr.NotIncluded
		masking dr.Masking
		marker  bool
		kept    bool
	}{
		"empty":                      {left: []dr.NotIncluded{{Kind: dr.TreeKindData, Name: dr.SecretStoreKeyFile, Reason: "it holds no whole key"}}, kept: true},
		"missing, and recorded lost": {marker: true, kept: true},
		"there, and not usable":      {masking: dr.Masking{DataTreesLeftOut: []string{"profile-homes"}}, kept: true},
		"whole":                      {},
	} {
		t.Run(name, func(t *testing.T) {
			for _, k := range dr.SealerKeyFiles {
				t.Setenv(k.Env, "")
			}
			dir := t.TempDir()
			h := newHarnessOptsFromStoreSource(t, harnessStoreSource{borrowed: openDRStore(t, dir)}, func(o *api.Options) {
				o.Version = "1.9.0"
				o.DR = &api.DRConfig{DataDir: dir, EngineKind: "sqlite", TreeSources: func(context.Context, string, []dr.KeyRef, *dr.LicenseCustody) ([]dr.TreeSource, []dr.NotIncluded, dr.Masking, error) {
					return nil, tc.left, tc.masking, nil
				}}
			})
			h.adminLogin()
			// Before the expired bundle is there: a first start that finds bundles keeps them all.
			if err := h.srv.SeedDefaultBackupSchedule(context.Background()); err != nil {
				t.Fatal(err)
			}
			if tc.marker {
				if err := os.WriteFile(filepath.Join(dir, dr.TOTPSeedKeyFile+dr.LostKeyMarkerExt), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(filepath.Join(dir, "backups"), 0o700); err != nil {
				t.Fatal(err)
			}
			expired := filepath.Join(dir, "backups", "expired.drbundle")
			f, err := os.OpenFile(expired, os.O_CREATE|os.O_WRONLY, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(writeDRMetadataBundle(t, f, &dr.Manifest{CreatedAt: due.AddDate(-1, 0, 0).Format(time.RFC3339), EngineKind: "sqlite",
				Store: dr.StoreSnapshot{Method: dr.MethodPITR, File: "external"}}), f.Close()); err != nil {
				t.Fatal(err)
			}
			if ran, err := h.srv.RunDueScheduledBackup(context.Background(), due); err != nil || !ran {
				t.Fatalf("scheduled backup: %v %v", ran, err)
			}
			if _, err := os.Stat(expired); (err == nil) != tc.kept {
				t.Fatalf("the expired bundle after the backup: %v, want it kept: %v", err, tc.kept)
			}
		})
	}
}
