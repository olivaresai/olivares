// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/audit"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/store"
)

func loadOfflineAuditSigner(dir string) (*audit.Signer, []ed25519.PublicKey, error) {
	key, err := loadAuditSigningKey(dir, slog.Default(), withoutMinting())
	if err != nil {
		return nil, nil, err
	}
	opts := []audit.Option{audit.WithPriorKeys(key.priors...)}
	checkpointKey, err := buildCheckpointKey(slog.Default())
	if err != nil {
		return nil, nil, err
	}
	if checkpointKey != nil {
		opts = append(opts, audit.WithCheckpointKey(checkpointKey))
	}
	signer, err := audit.NewSigner(key.priv, opts...)
	if err != nil {
		return nil, nil, err
	}
	return signer, key.priors, nil
}

type auditReadEngine struct {
	ledger       store.AuditReader
	signer       *audit.Signer
	auditPriors  []ed25519.PublicKey
	dataHandover *dataowner.Handover
}

func (e *auditReadEngine) Close() error {
	err := e.ledger.Close()
	return e.dataHandover.Finish(bootHandoverNote, err)
}

// auditVerifyBoot opens the ledger read-only with the installation's own keys: it
// never mints a key and never writes the store. A Community build refuses a Business
// custody posture (byok, hyok, an off-box signer, CMEK) with the edition code before
// it reads a key; in the Business build both checks pass.
//
// On a package install it reads the ledger the service keeps, with the key the service
// signs with: the server's configuration (useServerConfiguration) and, when no store is
// named, the PostgreSQL store the service runs on (serverPostgresStore). Without that,
// `sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant <id>`, as
// the guides write it, verified the SQLite file the first start left in the data
// directory of a postgres-prod server and called the server's healthy ledger corrupt
// (exit 1, "no-events"), and with the store named it checked the events against the
// data directory's key instead of the server's.
func auditVerifyBoot(cmd *cobra.Command, dataDir, engineName, dsn, ownerDSN string) (*auditReadEngine, error) {
	if dir, err := resolveExistingDataDir(dataDir); err == nil {
		if err := useServerConfiguration(cmd, dir); err != nil {
			return nil, err
		}
		if dsn == "" && !cmd.Flags().Changed("engine") {
			if config, flags, ok := serverPostgresStore(dir); ok {
				engineName, dsn = string(store.EnginePostgres), flags["dsn"]
				drNote(cmd, fmt.Sprintf("the service of this installation runs on PostgreSQL (%s): verifying that store", config))
			}
		}
	}
	if err := refuseBusinessCustodyInCommunity(); err != nil {
		return nil, err
	}
	if err := checkCMEKInstall(dataDir); err != nil {
		return nil, exitcode.New(exitcode.Edition, err)
	}
	if engineName == "sqlite" {
		if err := checkCMEKSQLiteStoreRef(cmd.Context(), dsn); err != nil {
			return nil, exitcode.New(exitcode.Edition, err)
		}
	}
	cfg, dir, err := offlineStoreConfig(cmd, dataDir, engineName, dsn, ownerDSN)
	if err != nil {
		return nil, err
	}
	// Opening a WAL-mode SQLite store read-only can still create -shm/-wal index
	// sidecars when the server is stopped. Hand any newly created sidecars back to
	// the data-directory owner so `sudo olivares audit verify` never leaves
	// root-owned files behind for the service account.
	var handover *dataowner.Handover
	if cfg.Engine == store.EngineSQLite {
		command := "olivares audit verify …"
		if cmd != nil {
			command = cmd.CommandPath() + " …"
		}
		handover, err = dataowner.Begin(dir, command, dataowner.StoreFile(dir, cfg.DSN)...)
		if err != nil {
			return nil, err
		}
	}
	signer, priors, err := loadOfflineAuditSigner(dir)
	if err != nil {
		return nil, handover.Finish(bootHandoverNote, err)
	}
	reader, err := coreengine.OpenAuditReader(cmd.Context(), cfg)
	if err != nil {
		return nil, handover.Finish(bootHandoverNote, err)
	}
	return &auditReadEngine{ledger: reader, signer: signer, auditPriors: priors, dataHandover: handover}, nil
}

type drReadEngine struct {
	ledger store.DRReader
	signer *audit.Signer
}

func (e *drReadEngine) Close() error { return e.ledger.Close() }

// drReadBoot opens a store snapshot read-only with the installation's own keys, for
// `dr backup` (the manifest) and `dr verify` (the restored scratch copy). Like
// auditVerifyBoot, a Community build refuses a Business custody posture (byok, hyok,
// an off-box signer, CMEK) with the edition code before it reads a key; in the
// Business build both checks pass.
func drReadBoot(ctx context.Context, dataDir, snapshot string) (*drReadEngine, error) {
	if err := refuseBusinessCustodyInCommunity(); err != nil {
		return nil, err
	}
	if err := checkCMEKInstall(dataDir); err != nil {
		return nil, exitcode.New(exitcode.Edition, err)
	}
	signer, _, err := loadOfflineAuditSigner(dataDir)
	if err != nil {
		return nil, err
	}
	reader, err := coreengine.OpenDRReader(ctx, store.Config{Engine: store.EngineSQLite, DSN: snapshot})
	if err != nil {
		return nil, err
	}
	return &drReadEngine{ledger: reader, signer: signer}, nil
}
