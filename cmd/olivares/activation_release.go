// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// activation_release.go is the way back from a paid license to Olivares AI Community.
//
// A licensed deployment that has decided nothing runs the add-ons the activation catalog calls
// active by default (the licensed defaults): the license turns them on by itself and the manifest
// marks their entries (ActivationSourceLicense). They were never an operator's choice, so when
// the license is released (`olivares deactivate`) or has ended (a Community start with no license
// in force), they are turned off here, the change is recorded for the audit log, and the operator
// is told in one sentence. An add-on an operator turned on stays: a Community start then refuses
// as it always did, and the refusal names it with the command that turns it off.
//
// None of it boots an engine. The manifest is changed under the lease every activation writer
// takes and published owned by the data directory's account before it is renamed into place; the
// audit record goes to a journal beside it (activationAuditJournalFile), which the engine appends
// to the audit ledger at its next start (drainActivationAuditJournal), before it serves.

// activationManifestLockFile is the activation lease's file: the Business build's manifest
// transaction takes the same one, by the same name.
const activationManifestLockFile = "enterprise-activation.lock"

// activationLockBudget bounds the wait for another activation writer.
var activationLockBudget = 2 * time.Second

var (
	errActivationLockBusy   = errors.New("another activation writer holds this data directory")
	errActivationLockUnsafe = errors.New("the activation lease path is not a regular file this writer may use")
)

// activationReleaseActor is who the release names in the manifest and the audit record.
const activationReleaseActor = "system:license-released"

// licenseRelease is what releaseLicensedDefaults did: the add-ons it turned off, and the
// add-ons an operator turned on that stay.
type licenseRelease struct {
	Released []string
	Kept     []string
}

// releaseLicensedDefaults turns off, in dataDir's activation manifest, every add-on the license
// turned on by itself, and records the change for the audit log. via says what released the
// license ("deactivate", "start without a license"). A data directory with no manifest, or one
// whose entries are all an operator's, changes nothing. A run by root over a directory another
// account owns gives what it writes to that account before each rename; a run by any other
// account that does not own the directory is refused before anything is written.
func releaseLicensedDefaults(dataDir, via string, now time.Time) (licenseRelease, error) {
	var out licenseRelease
	if _, err := os.Stat(ActivationManifestPath(dataDir)); errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	// A manifest with nothing the license turned on is not written, and no lease is taken: a
	// start that then refuses leaves the data directory as it found it. What is read here is
	// read again under the lease before anything changes.
	// A manifest that cannot be read is not touched either: what it activates cannot be told.
	peek, err := LoadActivationManifest(dataDir)
	if err != nil {
		return out, err
	}
	if !slices.ContainsFunc(peek.Entries, ActivationEntry.fromLicense) {
		out.Kept = keptAddons(peek.Entries)
		return out, nil
	}
	owner, err := dataowner.For(dataDir, "olivares …")
	if err != nil {
		return out, err
	}
	lease, err := lockActivationManifest(dataDir, owner)
	if err != nil {
		return out, err
	}
	defer func() { _ = lease.Close() }()
	m, err := LoadActivationManifest(dataDir)
	if err != nil {
		return out, err
	}
	released := map[string]bool{}
	kept := m.Entries[:0]
	for _, e := range m.Entries {
		if e.fromLicense() {
			released[e.Addon] = true
			continue
		}
		kept = append(kept, e)
	}
	out.Kept = keptAddons(kept)
	if len(released) == 0 {
		return out, nil
	}
	for key := range released {
		out.Released = append(out.Released, key)
	}
	sort.Strings(out.Released)
	m.Entries = kept
	if len(m.Modules) > 0 {
		m.Modules = slices.DeleteFunc(m.Modules, func(key string) bool { return released[normalizeAddonKey(key)] })
	}
	if m.Preset == ActivationSourceLicense || len(m.Entries) == 0 {
		m.Preset = ""
	}
	m.UpdatedBy = activationReleaseActor
	// Ensure the released manifest's timestamp sorts strictly after any same-second record so
	// reconcileActivation adopts the release instead of restoring the pre-release record.
	writeNow := now
	if prev := activationTime(m); !prev.IsZero() && !writeNow.UTC().Truncate(time.Second).After(prev) {
		writeNow = prev.Add(time.Second)
	}
	if err := writeActivationManifest(dataDir, m, writeNow, owner); err != nil {
		return licenseRelease{}, err
	}
	// The manifest is the durable record of the change; the audit record follows it. A journal
	// that cannot be written does not undo a release that is already in place: it is said.
	if err := appendActivationAuditLocked(dataDir, owner, activationAuditRecord{
		At: now.UTC().Format(time.RFC3339), Actor: activationReleaseActor, ActorKind: model.ActorSystem,
		Action: "enterprise.activation.released",
		Meta:   map[string]any{"deactivated": out.Released, "kept": activationListOrEmpty(out.Kept), "via": via},
	}); err != nil {
		return out, fmt.Errorf("the add-ons the license turned on are off (%s), but the audit record of it was not written: %w",
			strings.Join(out.Released, ", "), err)
	}
	return out, nil
}

// keptAddons are the add-ons of entries that stay active, sorted, each once.
func keptAddons(entries []ActivationEntry) []string {
	var out []string
	for _, e := range entries {
		if e.overlaid() && !slices.Contains(out, e.Addon) {
			out = append(out, e.Addon)
		}
	}
	sort.Strings(out)
	return out
}

func activationListOrEmpty(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

// licenseReleaseSentence is the one sentence that tells the operator what a release turned off.
func licenseReleaseSentence(r licenseRelease) string {
	if len(r.Released) == 0 {
		return ""
	}
	return fmt.Sprintf("The Olivares AI Business add-ons the license had turned on by itself are now off: %s (recorded in the audit log).",
		strings.Join(r.Released, ", "))
}

// licenseKeptSentence tells the operator which add-ons they turned on stay on, that a Community
// start refuses while they do, and the exact command that turns them off.
func licenseKeptSentence(r licenseRelease, dataDir string) string {
	if len(r.Kept) == 0 {
		return ""
	}
	return fmt.Sprintf("These add-ons an operator turned on stay on: %s. Olivares AI Community does not start while they are on: "+
		"to switch back to Community, first turn them off (any edition's binary does it, with no license): %s",
		strings.Join(r.Kept, ", "), enterpriseDisableCommand(r.Kept, dataDir))
}

// enterpriseDisableCommand is the command that turns keys off in dataDir's manifest. It needs no
// license, by design: an installation whose term has ended can always turn off what it no
// longer pays for.
func enterpriseDisableCommand(keys []string, dataDir string) string {
	return fmt.Sprintf("`sudo olivares enterprise disable %s --data-dir %s --yes`", strings.Join(keys, " "), shellQuote(dataDir))
}

// licenseInForce reports whether a license that entitles a paid edition is in force for
// dataDir, read the way the engine reads it (resolveLicense, then the data directory's trust):
// it verifies and its term has not ended. A license that is configured and cannot be read is
// reported as in force with the error: what it says cannot be told, so nothing is released.
func licenseInForce(dataDir string) (bool, error) {
	src, err := resolveLicense("", dataDir, osGetenv)
	if err != nil {
		return true, err
	}
	_, ok := newDataDirLicenseHolder(dataDir, src, nil, slog.Default()).claims()
	return ok, nil
}

// releaseLicensedDefaultsAtStart is the Community start's half: with no license in force, the
// add-ons the license turned on by itself are turned off before the start checks what the
// manifest activates, and log receives the one sentence. A Business build, or a license in
// force, changes nothing.
func releaseLicensedDefaultsAtStart(dataDir string, log *slog.Logger) {
	if thisEdition.name != "community" {
		return
	}
	dir := activationManifestDir(dataDir)
	if dir == "" {
		return
	}
	if _, err := os.Stat(ActivationManifestPath(dir)); err != nil {
		return
	}
	inForce, err := licenseInForce(dir)
	if err != nil {
		log.Warn("activation: the configured license cannot be read, so the add-ons it turned on stay as they are", "err", err)
		return
	}
	if inForce {
		return
	}
	r, err := releaseLicensedDefaults(dir, "start without a license", time.Now())
	if err != nil {
		log.Error("activation: the add-ons the license turned on by itself could not be turned off", "err", err)
		return
	}
	if s := licenseReleaseSentence(r); s != "" {
		log.Warn("activation: no license is in force on this server. "+s, "deactivated", r.Released)
	}
}

// --- the audit journal --------------------------------------------------------------------

// activationAuditJournalFile holds the audit records of activation changes a command made
// without an engine, one JSON object per line, until the engine appends them to the audit
// ledger at its next start. activationAuditDrainingFile is the journal an engine took to append.
const (
	activationAuditJournalFile  = "enterprise-activation.audit.jsonl"
	activationAuditDrainingFile = "enterprise-activation.audit.draining.jsonl"
)

// activationAuditRecord is one journaled audit event.
type activationAuditRecord struct {
	ID         string         `json:"id"`
	At         string         `json:"at"`
	Actor      string         `json:"actor"`
	ActorKind  string         `json:"actor_kind"`
	Action     string         `json:"action"`
	TargetKind model.Kind     `json:"target_kind,omitempty"`
	Meta       map[string]any `json:"meta,omitempty"`
}

// recordActivationAudit journals one audit record of an activation change a command made with
// no engine, under the activation lease. The caller must not hold the lease.
func recordActivationAudit(dataDir, actor, action string, meta map[string]any, now time.Time) error {
	return recordActivationAuditEntry(dataDir, activationAuditRecord{
		At: now.UTC().Format(time.RFC3339), Actor: actor, ActorKind: model.ActorUser, Action: action, Meta: meta,
	})
}

// recordActivationAuditEntry journals rec under the activation lease.
func recordActivationAuditEntry(dataDir string, rec activationAuditRecord) error {
	owner, err := dataowner.For(dataDir, "olivares …")
	if err != nil {
		return err
	}
	lease, err := lockActivationManifest(dataDir, owner)
	if err != nil {
		return err
	}
	defer func() { _ = lease.Close() }()
	return appendActivationAuditLocked(dataDir, owner, rec)
}

// appendActivationAuditLocked adds rec to the journal, under the lease the caller holds. The
// journal is published whole (writeAtomicOwned): a command stopped at any instant leaves the
// previous journal or the new one, owned by the account that reads it.
func appendActivationAuditLocked(dataDir string, owner *dataowner.Owner, rec activationAuditRecord) error {
	if rec.ID == "" {
		var b [12]byte
		if _, err := rand.Read(b[:]); err != nil {
			return err
		}
		rec.ID = hex.EncodeToString(b[:])
	}
	path := filepath.Join(dataDir, activationAuditJournalFile)
	prev, err := os.ReadFile(path) //nolint:gosec // the data directory's own journal
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if len(prev) > 0 && !bytes.HasSuffix(prev, []byte("\n")) {
		prev = append(prev, '\n')
	}
	return writeAtomicOwned(path, append(append(prev, line...), '\n'), 0o600, owner)
}

var drainActivationAuditMu sync.Mutex

// drainActivationAuditJournal appends the journaled audit records to the audit ledger, before
// the engine serves or once a server leads. The journal is taken under the lease (renamed aside),
// so a command or standby that journals meanwhile starts a new one; a journal taken by a start
// that stopped before it was appended is appended first. A standby touches nothing, and a ledger
// that refuses keeps the taken journal for the next leader.
func drainActivationAuditJournal(ctx context.Context, st store.Store, dataDir string, log *slog.Logger) {
	if st == nil || dataDir == "" {
		return
	}
	if l := st.Leader(); l != nil && !l.Active() {
		return
	}
	drainActivationAuditMu.Lock()
	defer drainActivationAuditMu.Unlock()
	journal := filepath.Join(dataDir, activationAuditJournalFile)
	draining := filepath.Join(dataDir, activationAuditDrainingFile)
	for range 2 {
		if l := st.Leader(); l != nil && !l.Active() {
			return
		}
		_, jerr := os.Stat(journal)
		_, derr := os.Stat(draining)
		if errors.Is(jerr, fs.ErrNotExist) && errors.Is(derr, fs.ErrNotExist) {
			return
		}
		if errors.Is(derr, fs.ErrNotExist) {
			lease, err := lockActivationManifest(dataDir, nil)
			if err != nil {
				log.Warn("activation: the audit records of offline activation changes wait for the next start", "err", err)
				return
			}
			err = os.Rename(journal, draining)
			_ = lease.Close()
			if errors.Is(err, fs.ErrNotExist) {
				return
			}
			if err != nil {
				log.Warn("activation: the audit records of offline activation changes wait for the next start", "err", err)
				return
			}
		}
		recs, err := readActivationAuditJournal(draining)
		if err != nil {
			log.Error("activation: the journal of offline activation changes cannot be read; it is kept", "path", draining, "err", err)
			return
		}
		actx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err = st.Mutate(actx, model.SystemTenantID, func(sc store.Scope) error {
			for _, rec := range recs {
				meta := map[string]any{}
				for k, v := range rec.Meta {
					meta[k] = v
				}
				meta["recorded_at"] = rec.At
				meta["journal_id"] = rec.ID
				if _, err := sc.Audit().Append(actx, model.AuditDraft{
					Actor: rec.Actor, ActorKind: rec.ActorKind, Action: rec.Action, TargetKind: rec.TargetKind, Meta: meta,
				}); err != nil {
					return err
				}
			}
			return nil
		})
		cancel()
		if errors.Is(err, store.ErrNotLeader) {
			return
		}
		if err != nil {
			log.Error("activation: the audit records of offline activation changes could not be appended; they are kept for the next start", "err", err)
			return
		}
		if err := os.Remove(draining); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Warn("activation: appended the offline activation changes to the audit log, but could not remove their journal", "path", draining, "err", err)
			return
		}
		if len(recs) > 0 {
			log.Info("activation: appended the audit records of offline activation changes", "records", len(recs))
		}
	}
}

func readActivationAuditJournal(path string) ([]activationAuditRecord, error) {
	f, err := os.Open(path) //nolint:gosec // the data directory's own journal
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []activationAuditRecord
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var rec activationAuditRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			return nil, fmt.Errorf("line %d: %w", len(out)+1, err)
		}
		out = append(out, rec)
	}
	return out, sc.Err()
}

// releaseRecordedLicensedDefaults is the Community start's second half, after this node's file was
// reconciled with the deployment settings record: a record that still carries add-ons the license
// turned on by itself (written by another node, or newer than this file) would put them back in
// this node's file. With no license in force they are released from the file again and the record
// is brought in step with it, audited, so the next start does not put them back either.
func releaseRecordedLicensedDefaults(ctx context.Context, p *productSettings, log *slog.Logger) {
	if thisEdition.name != "community" || p == nil || p.st == nil {
		return
	}
	doc, found, err := p.load(ctx)
	if err != nil || !found || doc.Activation == nil || !slices.ContainsFunc(doc.Activation.Entries, ActivationEntry.fromLicense) {
		return
	}
	if inForce, err := licenseInForce(p.dataDir); inForce || err != nil {
		return
	}
	r, err := releaseLicensedDefaults(p.dataDir, "start without a license", time.Now())
	if err != nil {
		log.Error("activation: the add-ons the license turned on by itself could not be turned off", "err", err)
		return
	}
	if s := licenseReleaseSentence(r); s != "" {
		log.Warn("activation: no license is in force on this server. "+s, "deactivated", r.Released)
	}
	node, err := LoadActivationManifest(p.dataDir)
	if err != nil {
		log.Error("activation: cannot read this node's activation file after the release", "err", err)
		return
	}
	actor, err := auth.NewSystemOperator("boot/activation-release", "record in the deployment settings that the add-ons the license turned on are off")
	if err != nil {
		log.Error("activation: cannot record the release in the deployment settings", "err", err)
		return
	}
	recorded := *node
	// Who changed it is in the audit event, not in the record; a release that left nothing keeps
	// its name there, so the deployment reads as undecided again (releasedByLicense).
	if !recorded.releasedByLicense() {
		recorded.UpdatedBy = ""
	}
	if err := p.write(ctx, actor, "deployment.settings.import", &recorded); err != nil {
		log.Error("activation: the add-ons the license turned on are off on this node, but the deployment settings still list them", "err", err)
	}
}
