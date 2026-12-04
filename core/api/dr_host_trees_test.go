// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/store"
)

// Review of: the nightly and console backup carries the network folders'
// units through the HostTrees hook, and nothing tested that path. A console backup
// must seal what the hook stages, list what it says is not carried, and remove the
// scratch directory it gave the hook.
func TestDRConsoleBackupCarriesTheHostTreesAndRemovesTheirScratch(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := audit.NewSigner(key)
	if err != nil {
		t.Fatal(err)
	}
	st, err := sqlstore.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(dir, "olivares.db"), SignEvent: signer.SignEvent}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.System(ctx, func(sys store.SystemScope) error { _, err := sys.EnsureSystemTenant(ctx); return err }); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "audit-signing.key"), []byte(base64.StdEncoding.EncodeToString(key)), 0o600); err != nil {
		t.Fatal(err)
	}
	const unit = "[Mount]\nWhat=//fileserver/projects\n"
	credential := dr.NotIncluded{Kind: dr.TreeKindData, Name: "netfolder-files-credential", Path: "/etc/olivares/netfolders/files.cred", Reason: "not carried"}
	var scratchSeen string
	// The composition packs a tree through a packer of its own (the accounts tree in a
	// child of its own SELinux domain); the console backup packs every tree through it.
	var packedThrough []string
	h := newHarnessOptsFromStoreSource(t, harnessStoreSource{borrowed: st}, func(o *api.Options) {
		o.Signer = signer
		o.Version = "1.10.2"
		o.DR = &api.DRConfig{
			DataDir: dir, EngineKind: "postgres",
			PostgresSnapshot: func(_ context.Context, out string) (api.DRBackupSnapshot, error) {
				if err := os.WriteFile(out, []byte("snapshot bytes"), 0o600); err != nil {
					return api.DRBackupSnapshot{}, err
				}
				sum, size, err := dr.FileSHA256(out)
				return api.DRBackupSnapshot{
					Store:    dr.StoreSnapshot{Method: dr.MethodPgDump, File: "store/dump.pgcustom", SHA256: sum, SizeBytes: size},
					Validate: func() error { return nil },
				}, err
			},
			HostTrees: func(_ context.Context, scratch string) ([]dr.TreeSource, []dr.NotIncluded, error) {
				scratchSeen = scratch
				units := filepath.Join(scratch, "netfolders")
				if err := os.MkdirAll(units, 0o755); err != nil {
					return nil, nil, err
				}
				if err := os.WriteFile(filepath.Join(units, "srv-olivares-mnt-files.mount"), []byte(unit), 0o644); err != nil {
					return nil, nil, err
				}
				return []dr.TreeSource{{Kind: dr.TreeKindData, Name: "netfolders", Path: units}}, []dr.NotIncluded{credential}, nil
			},
			PackTree: func(c *dr.KeyCipher, src dr.TreeSource, scratch string) (*dr.PackedTree, error) {
				packedThrough = append(packedThrough, src.Name)
				return dr.PackTree(c, src, scratch)
			},
		}
	})
	admin := h.adminLogin()
	const passphrase = "console-host-trees-passphrase"
	r := h.do("POST", "/v1/console/dr/backup", admin, map[string]any{"passphrase": passphrase}, nil)
	if r.code != http.StatusAccepted {
		t.Fatalf("backup: %d %s", r.code, r.raw)
	}
	waitForDRJob(t, h, admin, r)
	bundles, err := filepath.Glob(filepath.Join(dir, "backups", "*.drbundle"))
	if err != nil || len(bundles) != 1 {
		jobs := h.do("GET", "/v1/console/dr/jobs", admin, nil, nil)
		t.Fatalf("bundles = %v (%v); jobs %s", bundles, err, jobs.raw)
	}
	if scratchSeen == "" {
		t.Fatal("the console backup never called HostTrees")
	}
	if len(packedThrough) != 1 || packedThrough[0] != "netfolders" {
		t.Fatalf("the console backup packed %v through the configured packer, want the host tree", packedThrough)
	}
	if _, err := os.Stat(scratchSeen); !os.IsNotExist(err) {
		t.Fatalf("the scratch directory given to HostTrees is still there: %v", err)
	}

	f, err := os.Open(bundles[0])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	extracted := t.TempDir()
	manifest, params, err := dr.ExtractBundle(f, extracted)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := dr.OpenCipher([]byte(passphrase), params)
	if err != nil {
		t.Fatal(err)
	}
	if err := dr.VerifyBundleIntegrity(extracted, manifest, params, cipher, false); err != nil {
		t.Fatal(err)
	}
	carried := false
	for _, tree := range manifest.Trees {
		if tree.Kind == dr.TreeKindData && tree.Name == "netfolders" && len(tree.Files) == 1 && tree.Files[0].Path == "srv-olivares-mnt-files.mount" {
			carried = true
		}
	}
	if !carried {
		t.Fatalf("the console bundle does not carry the host tree: %+v", manifest.Trees)
	}
	listed := false
	for _, n := range manifest.NotIncluded {
		if n == credential {
			listed = true
		}
	}
	if !listed {
		t.Fatalf("the console bundle does not list what the host tree left out: %+v", manifest.NotIncluded)
	}
}
