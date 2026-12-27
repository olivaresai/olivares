// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/envconfig"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// retiredKeyCheckTimeout bounds the one call to the key service refuseRetiredAuditKey may make.
const retiredKeyCheckTimeout = 15 * time.Second

// refuseRetiredAuditKey stops a process whose audit signing key was retired, before it signs
// anything: a key transition (`olivares audit key-transition`) sealed the last entry that key
// may sign in a chain this installation writes. What it signs after that entry never verifies
// again, also once the current key is back. An old sealed envelope or key file put back after a
// rotation is how an installation gets here.
//
// A boot asks, a read-only command's too: it records the secrets it reads. The boot of a
// disaster-recovery command does not, because a bundle taken while that key was in use restores
// with no other. Those that write an entry ask before they do, each about the ledger it goes to:
// a backup with the engine stopped and a drill this installation's (openDRBackupLedger,
// recordDrill), and a restore the restored copy's (retiredRestoreKey). A key transition,
// which boots as they do (keyTransitionBoot), asks before its first boundary.
func refuseRetiredAuditKey(ctx context.Context, st store.Store, signer *audit.Signer, mode, dataDir string, log *slog.Logger) error {
	retired, err := auditKeyRetirements(ctx, st, signer.PublicKey())
	if err != nil {
		return fmt.Errorf("check the audit signing key against the key transitions of the ledger: %w", err)
	}
	if len(retired) == 0 {
		return nil
	}
	// A transition counts unless the off-box key it names did not sign it. One that cannot be
	// checked counts too: a refused start is undone by naming the right key, a ledger signed
	// with a retired one is not.
	offBox, offBoxErr := offBoxVerifier(ctx, signer)
	for _, r := range retired {
		var unchecked string
		switch {
		case offBoxErr != nil:
			unchecked = offBoxErr.Error()
		case r.SignedBy(offBox):
		case r.OffBoxKeyID == strings.TrimSpace(signer.CheckpointKey().KeyID()):
			log.Warn("audit: a key transition in the ledger retires the signing key in use, but its signature does not verify; it is ignored: run `olivares audit verify --strict` on that ledger",
				"tenant", r.Tenant, "seq", r.MarkerSeq)
			continue
		default:
			unchecked = "it names the off-box key " + r.OffBoxKeyID + ", which is not the one configured now"
		}
		return exitcode.New(exitcode.Refused, retiredAuditKeyError(r, unchecked, mode, dataDir))
	}
	return nil
}

// refuseRetiredAuditKey asks for an engine that has booted. It reads e.ledgers: e.store refuses
// an organization whose service is suspended, and this installation writes that ledger too.
func (e *engine) refuseRetiredAuditKey(ctx context.Context, dataDir string) error {
	return refuseRetiredAuditKey(ctx, e.ledgers, e.signer, e.auditKeyMode, dataDir, slog.Default())
}

// retiredRestoreKey reports whether the restored copy's own ledger retired the key in use. Only
// the backup of a server that went on with a retired key brings a restore here, and it restores
// with no other key. One that replaces an installation records itself in that copy: it stops, and
// the refusal says where this backup restores. Into an empty target the restore goes on and signs
// nothing: what it has to record is left to the next start, which signs with the current key.
func retiredRestoreKey(ctx context.Context, eng *engine, dataDir string, replaces bool) (bool, error) {
	err := eng.refuseRetiredAuditKey(ctx, dataDir)
	switch {
	case err == nil:
		return false, nil
	case exitcode.From(err) != exitcode.Refused:
		return false, err
	case replaces:
		return false, fmt.Errorf("this restore would record itself in a ledger that retired the key it signs with: %w. "+
			"To restore this backup, use the same key and an empty target, where a restore records nothing, and put the current key back before the engine starts", err)
	default:
		return true, nil
	}
}

// retiredRestoreKeyNote is what a restore that signed nothing (retiredRestoreKey) says.
const retiredRestoreKeyNote = "the ledger of this backup retired the audit signing key it restores with, so this restore recorded nothing. " +
	"Put the current key back before you start the engine: that start applies again the erasures this backup predates, and records where the add-ons' files are now"

// auditKeyRetirements reads the transitions that retired key in every chain this installation
// writes: the installation's own and each organization's, a suspended one included, so st is a
// store that does not refuse those. On PostgreSQL without the tenant inventory they are the
// organizations somebody belongs to.
func auditKeyRetirements(ctx context.Context, st store.Store, key ed25519.PublicKey) ([]audit.KeyRetirement, error) {
	var orgs []model.Org
	var authoritative bool
	if err := st.System(ctx, func(sys store.SystemScope) error {
		var err error
		orgs, authoritative, err = sys.ListOrgsVisible(ctx)
		return err
	}); err != nil {
		return nil, fmt.Errorf("read the visible orgs: %w", err)
	}
	tenants, err := tenantInventory(ctx, st, orgs, authoritative)
	if err != nil {
		return nil, err
	}
	chains := []model.TenantID{model.SystemTenantID}
	for _, tenant := range tenants {
		if !tenant.IsZero() && !tenant.IsSystem() {
			chains = append(chains, tenant)
		}
	}
	var retired []audit.KeyRetirement
	for _, tenant := range chains {
		err := st.View(ctx, tenant, func(sc store.Scope) error {
			found, err := audit.FindKeyRetirements(ctx, sc.Audit(), key)
			retired = append(retired, found...)
			return err
		})
		// Another region's organization has its chain on its own region's installation.
		if err != nil && !errors.Is(err, store.ErrResidencyViolation) {
			return nil, fmt.Errorf("read the ledger of tenant %s: %w", tenant, err)
		}
	}
	return retired, nil
}

// offBoxVerifier checks signatures of signer's off-box key alone: the on-box key in use
// cannot say whether it was retired.
func offBoxVerifier(ctx context.Context, signer *audit.Signer) (*audit.CheckpointVerifier, error) {
	key := signer.CheckpointKey()
	if key == nil {
		return nil, errors.New("no off-box signer (OLIVARES_LEDGER_SIGNER) is configured")
	}
	ctx, cancel := context.WithTimeout(ctx, retiredKeyCheckTimeout)
	defer cancel()
	v := audit.NewCheckpointVerifier()
	if err := v.AddCheckpointKey(ctx, key); err != nil {
		return nil, err
	}
	return v, nil
}

// refuseSecondBoundary stops a key transition for a key this ledger already retired in favor
// of another one: `olivares audit verify` fails for good on two boundaries for one key. A key
// made from an old sealed envelope, because the current one was lost, brings a transition here:
// that envelope names the key retired before as the last one in use.
func refuseSecondBoundary(ctx context.Context, log store.AuditLog, offBox *audit.CheckpointVerifier, prior, current ed25519.PublicKey) error {
	retired, err := audit.FindKeyRetirements(ctx, log, prior)
	if err != nil {
		return err
	}
	for _, r := range retired {
		if r.NewFingerprint == audit.KeyFingerprint(current) || !r.SignedBy(offBox) {
			continue
		}
		return fmt.Errorf("entry %d already retired this key after entry %d, and key %s took its place: a second boundary for it would make `olivares audit verify` fail for good. "+
			"Retire the key that signed since then: pass its public half with --prior-pubkey",
			r.MarkerSeq, r.PriorLastSeq, r.NewFingerprint)
	}
	return nil
}

// retiredAuditKeyError says which key was retired, where and by which one, and where to put
// the current key back.
func retiredAuditKeyError(r audit.KeyRetirement, unchecked, mode, dataDir string) error {
	ledger := "the installation's own ledger"
	if r.Tenant != model.SystemTenantID.String() {
		ledger = "the ledger of organization " + r.Tenant
	}
	if unchecked != "" {
		unchecked = " (the signature of that entry could not be checked: " + unchecked + ")"
	}
	var where string
	switch mode {
	case custodyModeCMEK:
		where = fmt.Sprintf("the sealed file %s names (%s); `olivares keys status --audit-envelope <file>` prints the fingerprint of the key in a sealed file",
			envAuditWrapped, strings.TrimSpace(envconfig.Get(envAuditWrapped)))
	case custodyModeBYOKEnv:
		where = envAuditKey
	case custodyModeBYOKFile:
		where = fmt.Sprintf("the file %s names (%s)", envAuditKeyFile, strings.TrimSpace(envconfig.Get(envAuditKeyFile)))
	default:
		where = fmt.Sprintf("%s, or name its file with %s", filepath.Join(dataDir, "audit-signing.key"), envAuditKeyFile)
	}
	return fmt.Errorf("the audit signing key in use was retired: entry %d of %s records that key %s signs nothing after entry %d and that key %s took its place%s. "+
		"Nothing was signed with it: `olivares audit verify` rejects for good what a retired key signs. "+
		"Put the current key back in %s. If it is lost, see %s",
		r.MarkerSeq, ledger, r.PriorFingerprint, r.PriorLastSeq, r.NewFingerprint, unchecked, where, keyRotationRunbook)
}
