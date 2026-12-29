// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/cron"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Backup schedules and restore policy persist in SYSTEM org settings.
// The minute-tick runner uses core/cron and the console's backup path.

// drScheduleSettingsKey holds the persisted schedule JSON in the SYSTEM
// tenant's org settings.
const drScheduleSettingsKey = "dr.schedule"

// drScheduleActor is the audit actor recorded for unattended scheduled runs.
const drScheduleActor = "backup-scheduler"

// persistedDRSchedule is the stored subset of drSchedule: config + last-run
// bookkeeping. NextRun is never stored (derived from the cron on read).
type persistedDRSchedule struct {
	drProtection
	drVerificationResult
	LastBundle         string `json:"last_bundle,omitempty"`
	LastBackup         string `json:"last_backup,omitempty"`
	Enabled            bool   `json:"enabled"`
	Cron               string `json:"cron"`
	RetainDays         int    `json:"retain_days"`
	RequireDualControl *bool  `json:"require_dual_control_restore"`
	// Disarming takes effect at the persisted instant, never a process-local timer.
	DualControlDisarmAt string `json:"dual_control_disarm_effective_at,omitempty"`
	// The disarmer remains subject to the gate after the delay and across restarts.
	DualControlDisarmBy  string `json:"dual_control_disarm_requested_by,omitempty"`
	LastRun              string `json:"last_run,omitempty"`
	LastRunStatus        string `json:"last_run_status,omitempty"`
	LastRunError         string `json:"last_run_error,omitempty"`
	LastRunFailureReason string `json:"last_run_failure_reason,omitempty"`
	// LastRunUnknownContent is drSchedule.LastRunUnknownContent.
	LastRunUnknownContent []string `json:"last_run_unknown_content,omitempty"`
	// LastRunRetry and LastVerifyRetry are drSchedule's.
	LastRunRetry    bool   `json:"last_run_retry,omitempty"`
	LastVerifyRetry bool   `json:"last_verify_retry,omitempty"`
	OffsiteLock     string `json:"offsite_lock,omitempty"`
	// Since is when the engine seeded the default schedule: before any run, the
	// cadences count from it, so a fresh install does not back up at its first tick.
	Since string `json:"since,omitempty"`
}

// readPersistedDRSchedule reads the stored schedule out of the estate. found is
// false when nothing has been configured yet (no system tenant, or no key), which
// is the zero schedule rather than an error; a present-but-unreadable record IS an
// error, because a corrupt record must never decode to an open gate.
func readPersistedDRSchedule(ctx context.Context, st store.Store) (persistedDRSchedule, bool, error) {
	var (
		raw   string
		found bool
	)
	err := st.View(ctx, model.SystemTenantID, func(sc store.Scope) error {
		org, err := sc.Org(ctx)
		if err != nil {
			return err
		}
		v, ok := org.Settings[drScheduleSettingsKey]
		if !ok {
			return nil
		}
		found = true
		var typeOK bool
		raw, typeOK = v.(string)
		if !typeOK {
			return fmt.Errorf("corrupt %s setting: want JSON string, got %T", drScheduleSettingsKey, v)
		}
		return nil
	})
	if errors.Is(err, store.ErrNotFound) {
		return persistedDRSchedule{}, false, nil // system tenant not provisioned yet
	}
	if err != nil {
		return persistedDRSchedule{}, false, err
	}
	if !found {
		return persistedDRSchedule{}, false, nil
	}
	if strings.TrimSpace(raw) == "" {
		return persistedDRSchedule{}, false, fmt.Errorf("corrupt %s setting: empty JSON string", drScheduleSettingsKey)
	}
	var p persistedDRSchedule
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return persistedDRSchedule{}, false, fmt.Errorf("corrupt %s setting: %w", drScheduleSettingsKey, err)
	}
	return p, true, nil
}

// armedDualControl defaults a missing restore-policy field to armed.
// Console and CLI readers share this fail-closed legacy default.
func (p persistedDRSchedule) armedDualControl() bool {
	if p.RequireDualControl == nil {
		return true
	}
	return *p.RequireDualControl
}

// ReadDualControlRestorePolicy reads the effective console restore gate at now
// for the CLI restore declaration. found is false without a stored schedule.
func ReadDualControlRestorePolicy(ctx context.Context, st store.Store, now time.Time) (armed, found bool, err error) {
	p, found, err := readPersistedDRSchedule(ctx, st)
	if err != nil || !found {
		return false, found, err
	}
	// A disarm requires both its instant and its requester; an incomplete record
	// leaves the gate armed, just as the console reader does.
	sched := drSchedule{
		RequireDualControl: p.armedDualControl(),
		DisarmAt:           p.DualControlDisarmAt,
		DisarmBy:           p.DualControlDisarmBy,
	}
	return sched.dualControlArmed(now), true, nil
}

// loadDRSchedule reloads the persisted schedule. Missing state is unconfigured;
// unreadable state is an error and must not reset the restore gate. seed stores
// the first-start default when none is stored; only the leader-gated tick passes
// it, so the node whose backup directory the schedule prunes is the one that
// decides its retention. The single-node appliance seeds at boot.
func (s *Server) loadDRSchedule(ctx context.Context, seed bool) error {
	if s.drSvc == nil {
		return nil
	}
	p, found, err := readPersistedDRSchedule(ctx, s.st)
	if err != nil {
		return err
	}
	// The appliance holds custody of its key on every start. Elsewhere the key is
	// made at the first start; a later start never fails on a missing one, because a
	// schedule saved before this key existed ran on an operator passphrase.
	if s.drSvc.cfg.Appliance || (s.drSvc.autoRecoveryKey && !found) {
		if err := s.prepareRecoveryKey(!found); err != nil {
			return err
		}
	}
	if found {
		policy := drScheduleRequest{LocalTarget: &p.LocalTarget, VerifyCron: &p.VerifyCron, Offsite: p.Offsite}
		if p.RPOHours != 0 {
			policy.RPOHours = &p.RPOHours
		}
		if p.RTOMinutes != 0 {
			policy.RTOMinutes = &p.RTOMinutes
		}
		if err := validateDRProtection(policy); err != nil {
			return fmt.Errorf("stored DR protection policy: %w", err)
		}
	}
	// No stored schedule: protect the install from its first start. A stored one,
	// including one emptied on purpose, is never replaced.
	if !found && !seed && !s.drSvc.cfg.Appliance {
		s.drSvc.setSchedule(func(d *drSchedule) { *d = drSchedule{} })
		return nil
	}
	if !found {
		retain := 30
		// Bundles an upgraded install made before this default are the operator's:
		// keep every one until an administrator sets a retention. A directory that
		// cannot be listed may hold them too.
		if !s.drSvc.cfg.Appliance {
			entries, err := os.ReadDir(s.drSvc.cfg.BackupDir)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				s.log.Warn("dr: backup directory unreadable; the default schedule keeps every bundle", "err", err)
				retain = 0
			}
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".drbundle") {
					retain = 0
				}
			}
		}
		initial := drSchedule{Enabled: true, Cron: "0 2 * * *", Retain: retain,
			drProtection: drProtection{VerifyCron: "0 3 * * 0", RPOHours: 24},
			Since:        s.clock.Now().Time().UTC().Format(time.RFC3339)}
		if err := s.saveDRSchedule(ctx, initial); err != nil {
			return err
		}
		s.drSvc.setSchedule(func(d *drSchedule) { *d = initial })
		return nil
	}
	requireDualControl := p.armedDualControl()
	s.drSvc.setSchedule(func(d *drSchedule) {
		d.drProtection = p.drProtection
		d.drVerificationResult = p.drVerificationResult
		d.LastBundle = p.LastBundle
		d.LastBackup = p.LastBackup
		d.Enabled = p.Enabled
		d.Cron = p.Cron
		d.Retain = p.RetainDays
		d.RequireDualControl = requireDualControl
		d.DisarmAt = p.DualControlDisarmAt
		d.DisarmBy = p.DualControlDisarmBy
		d.LastRun = p.LastRun
		d.LastRunStatus = p.LastRunStatus
		d.OffsiteLock = p.OffsiteLock
		d.Since = p.Since
		d.LastRunError = p.LastRunError
		d.LastRunFailureReason = p.LastRunFailureReason
		d.LastRunUnknownContent = p.LastRunUnknownContent
		d.LastRunRetry = p.LastRunRetry
		d.LastVerifyRetry = p.LastVerifyRetry
		if d.failedBeforeFirstBackup() {
			d.drVerificationResult = drVerificationResult{}
		}
	})
	return nil
}

// saveDRSchedule persists a schedule state into the SYSTEM tenant's org
// settings — a read-modify-write of the FULL settings map inside one Mutate tx
// (SetOrgSettings REPLACES the map, so sibling keys must ride along).
func (s *Server) saveDRSchedule(ctx context.Context, sched drSchedule) error {
	return s.persistDRSchedule(ctx, sched, "")
}

// persistDRSchedule saves sched in the estate settings and, in the same
// transaction, appends the system entry action names (when not empty) and any
// entries given in extra, so a recorded change is never saved without its record.
func (s *Server) persistDRSchedule(ctx context.Context, sched drSchedule, action string, extra ...*model.AuditDraft) error {
	requireDualControl := sched.RequireDualControl
	p := persistedDRSchedule{
		LastBundle:            sched.LastBundle,
		LastBackup:            sched.LastBackup,
		drProtection:          sched.drProtection,
		drVerificationResult:  sched.drVerificationResult,
		Enabled:               sched.Enabled,
		Cron:                  sched.Cron,
		RetainDays:            sched.Retain,
		RequireDualControl:    &requireDualControl,
		DualControlDisarmAt:   sched.DisarmAt,
		DualControlDisarmBy:   sched.DisarmBy,
		LastRun:               sched.LastRun,
		LastRunStatus:         sched.LastRunStatus,
		OffsiteLock:           sched.OffsiteLock,
		Since:                 sched.Since,
		LastRunError:          sched.LastRunError,
		LastRunFailureReason:  sched.LastRunFailureReason,
		LastRunUnknownContent: sched.LastRunUnknownContent,
		LastRunRetry:          sched.LastRunRetry,
		LastVerifyRetry:       sched.LastVerifyRetry,
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.st.Mutate(ctx, model.SystemTenantID, func(sc store.Scope) error {
		org, err := sc.Org(ctx)
		if err != nil {
			return err
		}
		settings := org.Settings
		if settings == nil {
			settings = map[string]any{}
		}
		settings[drScheduleSettingsKey] = string(raw)
		_, err = sc.SetOrgSettings(ctx, settings, org.Version)
		if err == nil && action != "" {
			_, err = sc.Audit().Append(ctx, model.AuditDraft{Actor: drScheduleActor, ActorKind: "system", Action: action, Meta: drVerifyAuditMeta(sched)})
		}
		for _, draft := range extra {
			if err != nil {
				break
			}
			if draft == nil {
				continue
			}
			var event model.AuditEvent
			if event, err = sc.Audit().Append(ctx, *draft); err == nil && event.Seq == 0 {
				err = store.ErrAuditSpoolFull
			}
		}
		return err
	})
}

// drVerifyAuditMeta is what the ledger records for a scheduled restore test: the
// verdict and the restore time against the RTO target, so an auditor reads the
// test from the ledger without the console.
func drVerifyAuditMeta(sched drSchedule) map[string]any {
	meta := map[string]any{"status": sched.LastVerifyStatus, "bundle": sched.LastBundle, "verified_at": sched.LastVerify}
	if sched.LastVerifyFailureReason != "" {
		meta["failure_reason"] = sched.LastVerifyFailureReason
	}
	if len(sched.LastVerifyUnknownContent) > 0 {
		meta["unknown_content"] = sched.LastVerifyUnknownContent
	}
	if drVerifyRestored(sched) {
		meta["rto_ms"] = sched.LastVerifyRTOMillis
		meta["rto_target_ms"] = int64(sched.RTOMinutes) * 60_000
		meta["rto_exceeded"] = sched.rtoExceeded()
	}
	return meta
}

// SeedDefaultBackupSchedule ensures the default backup schedule is persisted on
// an unseeded install without evaluating or running a due backup or restore
// test. An existing schedule (including one disabled on purpose) keeps its settings; a run
// that the last server process did not finish gets its outcome here, at the start.
func (s *Server) SeedDefaultBackupSchedule(ctx context.Context) error {
	if s.drSvc == nil {
		return nil
	}
	s.drSvc.scheduleOpMu.Lock()
	defer s.drSvc.scheduleOpMu.Unlock()
	if err := s.loadDRSchedule(ctx, true); err != nil {
		return fmt.Errorf("dr schedule: seed default state: %w", err)
	}
	return s.settleInterruptedRuns(ctx)
}

// ScheduledBackupConfigured reloads the persisted state and reports whether an
// backup or verification cadence is configured. It neither evaluates nor claims a due instant.
func (s *Server) ScheduledBackupConfigured(ctx context.Context) (bool, error) {
	if s.drSvc == nil {
		return false, nil
	}
	s.drSvc.scheduleOpMu.Lock()
	defer s.drSvc.scheduleOpMu.Unlock()
	if err := s.loadDRSchedule(ctx, false); err != nil {
		return false, err
	}
	sched := s.drSvc.scheduleSnapshot()
	return (sched.Enabled && strings.TrimSpace(sched.Cron) != "") || sched.VerifyCron != "", nil
}

// RunDueScheduledBackup runs a due backup through the console backup path,
// applies retention and records the outcome. Disabled or absent DR is a no-op.
func (s *Server) RunDueScheduledBackup(ctx context.Context, now time.Time) (bool, error) {
	if s.drSvc == nil {
		return false, nil
	}
	s.drSvc.scheduleOpMu.Lock()
	defer s.drSvc.scheduleOpMu.Unlock()

	// A standby may have been running since before the current leader changed the
	// schedule. Refresh from the shared estate on every leader-gated tick so a
	// promotion never evaluates boot-time state or a stale last_run.
	if err := s.loadDRSchedule(ctx, true); err != nil {
		return false, fmt.Errorf("dr schedule: reload persisted state: %w", err)
	}
	if err := s.settleInterruptedRuns(ctx); err != nil {
		return false, err
	}
	if time.Since(s.drSvc.interruptedSeen) < drInterruptedSettle {
		return false, nil
	}
	ctx, cancel := s.whileLeading(ctx)
	defer cancel()
	ran, backupErr := s.runDueBackup(ctx, now)
	_, verifyErr := s.runDueVerification(ctx, now)
	return ran, errors.Join(backupErr, verifyErr)
}

// The caller serializes both independent schedules under scheduleOpMu.
func (s *Server) runDueBackup(ctx context.Context, now time.Time) (bool, error) {
	now = now.UTC()
	sched := s.drSvc.scheduleSnapshot()
	if !sched.Enabled || strings.TrimSpace(sched.Cron) == "" {
		return false, nil
	}
	spec, err := cron.Parse(sched.Cron)
	if err != nil {
		// PUT validates the spec, so this only happens on a hand-edited estate:
		// loud, and no silent "schedule on, backups off".
		return false, fmt.Errorf("dr schedule: stored cron %q is invalid: %w", sched.Cron, err)
	}
	var last time.Time
	if sched.LastRun != "" {
		if t, perr := time.Parse(time.RFC3339, sched.LastRun); perr == nil {
			last = t
		}
	}
	if last.IsZero() {
		last = sched.firstDueAfter(now)
	}
	due := spec.DueSince(last, now)
	if !due && !sched.retriesBackup() {
		return false, nil
	}

	// Claim the due instant BEFORE touching the filesystem. If leadership moves
	// during a long backup, the promoted node reloads this last_run and will not
	// fire the same cron instant again. A claim that cannot be persisted fails
	// closed: at-most-once execution is more important than an unrecorded backup.
	claimed := sched
	claimed.LastRun = now.Format(time.RFC3339)
	claimed.LastRunStatus = drJobRunning
	claimed.LastRunError = ""
	claimed.LastRunFailureReason = ""
	claimed.LastRunUnknownContent = nil
	claimed.LastRunRetry = !due
	if err := s.saveDRSchedule(ctx, claimed); err != nil {
		return false, fmt.Errorf("dr schedule: claim due instant: %w", err)
	}
	s.drSvc.setSchedule(func(d *drSchedule) { *d = claimed })

	passphrase, err := s.drSchedulePassphrase()
	if err != nil {
		s.recordScheduledRun(ctx, now, drJobFailed, err.Error(), "", nil)
		return false, fmt.Errorf("dr schedule: %w", err)
	}
	if err := s.drSvc.ensureBackupDir(); err != nil {
		s.recordScheduledRun(ctx, now, drJobFailed, err.Error(), "", nil)
		return false, fmt.Errorf("dr schedule: backup dir: %w", err)
	}

	job := s.drSvc.jobs.create(drJobBackup, "scheduled backup")
	s.runBackup(ctx, job.ID, passphrase, "scheduled backup", drScheduleActor)
	done, ok := s.drSvc.jobs.get(job.ID)
	// When undeclared data-dir content was present, runBackup wrote and kept the bundle
	// (matching `olivares dr backup` exit 7) and ended the job as failed with
	// failure_reason="unknown_content". Replicate/retain the written bundle and record
	// the scheduled run as failed with the reason and omitted paths.
	bundleWritten := ok && (done.Status == drJobCompleted || (done.Status == drJobFailed && done.FailureReason == drFailureUnknownContent && done.BundleID != ""))
	if !bundleWritten {
		msg := "job disappeared from tracker"
		if ok && done.Error != "" {
			msg = done.Error
		}
		s.recordCutShortOr(ctx, now, claimed.LastRunRetry, msg, "", nil)
		return false, fmt.Errorf("dr schedule: backup failed: %s", msg)
	}

	s.drSvc.setSchedule(func(d *drSchedule) { d.LastBundle = done.BundleID; d.LastBackup = done.StartedAt })
	// An earlier bundle, here or offsite, may be the only copy of what this one lacks.
	prune := len(done.notCarried) == 0
	if !prune {
		s.log.Warn("dr: retention skipped, no earlier backup is deleted: this backup does not carry what not_carried lists, and an earlier one may be the only copy; `olivares doctor` says what is lost and how to recover",
			"bundle", done.BundleID, "not_carried", done.notCarried)
	}
	var offsiteErr error
	if sched.Offsite != nil {
		var lock string
		lock, offsiteErr = s.replicateScheduledBackup(ctx, sched.Offsite, done.BundlePath, now, prune)
		if lock != "" {
			s.drSvc.setSchedule(func(d *drSchedule) { d.OffsiteLock = lock })
		}
	}
	// Copy outages must not suspend the local retention policy.
	if prune {
		s.applyScheduleRetention(sched.Retain, done.BundleID, now)
	}
	if offsiteErr != nil {
		s.recordCutShortOr(ctx, now, claimed.LastRunRetry, offsiteErr.Error(), done.FailureReason, done.UnknownContent)
		return false, fmt.Errorf("dr schedule: offsite copy: %w", offsiteErr)
	}
	s.recordScheduledRun(ctx, now, done.Status, done.Error, done.FailureReason, done.UnknownContent)
	if done.Status == drJobFailed {
		s.log.Warn("dr: scheduled backup failed (unknown_content); bundle kept", "job", job.ID, "bundle", done.BundleID, "paths", done.UnknownContent)
		return true, nil
	}
	s.log.Info("dr: scheduled backup completed", "job", job.ID, "bundle", done.BundleID, "retain_days", sched.Retain)
	return true, nil
}

// drSchedulePassphrase reads the unattended-backup passphrase from the
// configured file (the same $OLIVARES_DR_PASSPHRASE_FILE the CLI DR commands
// use). No file configured is an error, not a silent skip.
func (s *Server) drSchedulePassphrase() (string, error) {
	path := strings.TrimSpace(s.drSvc.cfg.PassphraseFile)
	if path == "" {
		return "", errors.New("scheduled backups need a passphrase file (set OLIVARES_DR_PASSPHRASE_FILE); none is configured")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read DR passphrase file: %w", err)
	}
	pass := strings.TrimSpace(string(raw))
	if pass == "" {
		return "", fmt.Errorf("DR passphrase file %s is empty", path)
	}
	if msg := drPassphraseFloorError(pass); msg != "" {
		return "", errors.New(msg)
	}
	return pass, nil
}

// recordScheduledRun stores the outcome of a scheduled run (memory + estate).
// A persistence failure is logged, never escalated: the run itself already
// succeeded or failed on its own merits. A stop has already canceled ctx when the run
// it cut short comes here, and its outcome is saved all the same (afterStop).
func (s *Server) recordScheduledRun(ctx context.Context, now time.Time, status, errMsg, failureReason string, unknown []string) {
	s.drSvc.setSchedule(func(d *drSchedule) {
		d.LastRun = now.UTC().Format(time.RFC3339)
		d.LastRunStatus = status
		d.LastRunError = errMsg
		d.LastRunFailureReason = failureReason
		d.LastRunUnknownContent = unknown
	})
	ctx, cancel := afterStop(ctx)
	defer cancel()
	if err := s.saveDRSchedule(ctx, s.drSvc.scheduleSnapshot()); err != nil {
		s.log.Warn("dr: could not persist scheduled-run bookkeeping", "err", err)
	}
	if errMsg != "" {
		s.log.Error("dr: scheduled backup failed", "err", errMsg)
	}
}

// applyScheduleRetention prunes bundles older than retainDays in the backup
// directory (core/dr.PlanAge — the flat age policy the console's retain_days
// field promises), never deleting the bundle just written. Best-effort: a
// prune failure never fails the backup that produced a valid bundle.
func (s *Server) applyScheduleRetention(retainDays int, keepName string, now time.Time) {
	if retainDays <= 0 {
		return
	}
	pin, err := s.drSvc.openBackupDirectory()
	if err != nil {
		s.log.Warn("dr: retention target unavailable", "err", err)
		return
	}
	defer pin.Close()
	dir := pin.Path
	matches, err := filepath.Glob(filepath.Join(dir, "*.drbundle"))
	if err != nil {
		s.log.Warn("dr: retention prune skipped", "err", err)
		return
	}
	metas := make([]dr.BundleMeta, 0, len(matches))
	for _, m := range matches {
		manifest := s.inspectBundle(m, true)
		if manifest == nil {
			s.log.Warn("dr: retention kept unreadable bundle", "bundle", filepath.Base(m))
			continue
		}
		createdAt, err := time.Parse(time.RFC3339, manifest.CreatedAt)
		if err != nil {
			s.log.Warn("dr: retention kept bundle with invalid created_at", "bundle", filepath.Base(m), "created_at", manifest.CreatedAt, "err", err)
			continue
		}
		metas = append(metas, dr.BundleMeta{Name: filepath.Base(m), CreatedAt: createdAt})
	}
	plan := dr.PlanAge(metas, retainDays, now)
	for _, b := range plan.Delete {
		if b.Name == keepName {
			continue
		}
		if err := os.Remove(filepath.Join(dir, b.Name)); err != nil {
			s.log.Warn("dr: could not prune bundle", "bundle", b.Name, "err", err)
			continue
		}
		s.log.Info("dr: pruned bundle past retention", "bundle", b.Name, "retain_days", retainDays)
	}
}

// nextDRCronAfter scans for the next minute within 366 days; ok=false omits next_run.
func nextDRCronAfter(spec cron.Spec, from time.Time) (time.Time, bool) {
	t := from.UTC().Truncate(time.Minute).Add(time.Minute)
	limit := t.Add(366 * 24 * time.Hour)
	for ; t.Before(limit); t = t.Add(time.Minute) {
		if spec.Matches(t) {
			return t, true
		}
	}
	return time.Time{}, false
}
