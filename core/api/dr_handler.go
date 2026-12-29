// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"modernc.org/sqlite"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/cron"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/envconfig"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// DRBackupSnapshot retains the native payload check until the bundle is written.
type DRBackupSnapshot struct {
	Store    dr.StoreSnapshot
	Validate func() error
}

// DRConfig enables the disaster-recovery console surface when set in Options.
// PostgreSQL snapshots are supplied by the native command composition root.
type DRConfig struct {
	DataDir string
	// Appliance enables first-boot recovery custody and unattended backup defaults.
	Appliance        bool
	EngineKind       string
	Edition          string
	BackupDir        string
	PostgresSnapshot func(context.Context, string) (DRBackupSnapshot, error)
	// PostgresRestore restores only a separate empty db-init target; it never replaces live custody.
	PostgresRestore func(context.Context, string, string, DRPostgresRestoreTarget) (string, error)
	// PassphraseFile supplies scheduled backups with their encryption passphrase.
	// An empty path makes the runner refuse the backup.
	PassphraseFile string
	// SealKeys supplies the installation custody required to recover stored content,
	// and the sealer probes a restore checks its keys against. A failure aborts the
	// backup; the signing-only fallback is used only when nil.
	SealKeys func(*dr.KeyCipher) (map[string][]byte, []dr.KeyRef, []dr.SealerProbe, error)
	// SealLicense seals this server's license files beside the keys (dr.LicenseCustody) and names
	// a license it leaves out; nil carries none.
	SealLicense func(*dr.KeyCipher) (map[string][]byte, *dr.LicenseCustody, []dr.NotIncluded, error)
	// RestoreLicense puts back what a restore on this server gets of the bundle's license (on the
	// server the bundle was made on, the files it lacks; elsewhere only the trust document) and
	// returns what it says about it; nil restores none. It never fails the restore.
	RestoreLicense func(work string, m *dr.Manifest, cipher *dr.KeyCipher) string
	// NotCarried returns, one line each, what an older version left out of the bundle without
	// saying so, for the notes of a completed restore; nil says nothing.
	NotCarried func(m *dr.Manifest) []string
	// CheckAuditKey refuses a restore after which this server would sign and verify the ledger
	// under another audit key than the bundle's: an operator's key configured here takes the
	// place of the restored file. Nil checks nothing.
	CheckAuditKey func(m *dr.Manifest) error
	// Getenv reads the effective sealer overrides used by the engine at boot.
	// Nil uses the process environment for standalone API compositions.
	Getenv func(string) string
	// RegisterSchema is the register func the live store was opened with. Backup and restore
	// scratch verification opens the snapshot with it: the guard edition and epoch derive
	// from the registered tables, so a registry holding only the core tables computes a
	// different edition from the one the snapshot records and refuses every real install.
	RegisterSchema func(store.ExtensionRegistry) error
	// QuiesceStore stops and drains the boot-owned SQLite pool. It must leave
	// serving unavailable until restart, including on failure.
	QuiesceStore func(context.Context) error
	// TreeSources lists the directories a backup carries beside the store: the data
	// directory's sign-ins and homes and the registered folders, read from the
	// snapshot path it is given, each file that holds a stored secret value carried as a masked
	// copy. It reports how many stored values it read to mask them, which the backup's one
	// ledger entry records (a count, never a name or a value). keys and license are what this
	// backup sealed, so every other file of the data directory is named as left out or unknown.
	// Nil carries none.
	TreeSources func(ctx context.Context, snapshot string, keys []dr.KeyRef, license *dr.LicenseCustody) (sources []dr.TreeSource, left []dr.NotIncluded, masking dr.Masking, err error)
	// HostTrees lists host files outside the data directory that a backup carries, such
	// as the network folders' mount units, copied by the composition into scratch, a
	// directory the backup removes once the bundle is written. Nil carries none.
	HostTrees func(ctx context.Context, scratch string) ([]dr.TreeSource, []dr.NotIncluded, error)
	// PackTree and RestoreTree pack a tree for a backup and restore one; nil is dr.PackTree
	// and dr.RestoreTree. The composition packs and restores the accounts tree, which holds
	// the persons' homes, in a child of its own SELinux domain: the engine reads none.
	PackTree    dr.TreePacker
	RestoreTree dr.TreeUnpacker
	// Alert raises a finding for one organization when the scheduled restore test
	// misses the operator's RTO target. Nil raises none; the test is sealed in the
	// ledger either way. The title is all an organization sees: no bundle, no timing.
	Alert func(ctx context.Context, tenant model.TenantID, title string) error
}

// drService wraps the DR configuration and in-memory job tracker.
type drService struct {
	cfg  DRConfig
	jobs *drJobTracker
	// An explicit file remains operator-owned even when it names the default path.
	autoRecoveryKey bool
	// Serving stays unavailable once promotion starts; restart reloads custody.
	restartRequired atomic.Bool
	maintenanceJob  string // protected by smu
	// Schedule and restore policy persist in estate settings and reload at boot.
	// smu protects snapshots; scheduleOpMu serializes reloads and updates.
	smu          sync.Mutex
	scheduleOpMu sync.Mutex
	schedule     *drSchedule
	// interruptedSeen is when this process last found a run nobody finished
	// (settleInterruptedRuns); under scheduleOpMu.
	interruptedSeen time.Time
	// Pending approvals are process-local; restart requires a new restore request.
	pmu     sync.Mutex
	pending map[string]*pendingRestore
	// pendingDeletes are backup deletes held by the dual-control gate, by backup id
	// (under pmu). Process-local too: a restart asks for the delete again.
	pendingDeletes map[string]*pendingDelete
	// folderRestoreMu admits one folder copy at a time (RestoreFolderBackup).
	folderRestoreMu sync.Mutex
	// restoreBoundary, when set (tests only), is called at each step boundary of
	// a console restore, so a test can stop it there.
	restoreBoundary func(stage string)
}

// atRestoreBoundary marks a step boundary of a console restore.
func (ds *drService) atRestoreBoundary(stage string) {
	if ds.restoreBoundary != nil {
		ds.restoreBoundary(stage)
	}
}

// drSchedule holds the current backup schedule configuration and DR policy.
// NextRun is DERIVED from the cron spec on read; the rest round-trips through
// the persisted estate settings (dr_schedule.go).
type drSchedule struct {
	drProtection
	drVerificationResult
	LastBundle       string  `json:"-"`
	LastBackup       string  `json:"last_backup,omitempty"`
	BackupAgeSeconds *int64  `json:"backup_age_seconds,omitempty"`
	RPOExceeded      *bool   `json:"rpo_exceeded,omitempty"`
	RTOExceeded      *bool   `json:"rto_exceeded,omitempty"`
	TargetFreeBytes  *uint64 `json:"target_free_bytes,omitempty"`
	Enabled          bool    `json:"enabled"`
	Cron             string  `json:"cron"`
	Retain           int     `json:"retain_days"`
	LastRun          string  `json:"last_run,omitempty"`
	NextRun          string  `json:"next_run,omitempty"`
	// LastRunStatus/LastRunError record the outcome of the most recent SCHEDULED
	// run ("completed"/"failed"), so the console shows a failing schedule honestly
	// instead of a silent gap in the backup directory. A run cut short is "failed" with
	// LastRunFailureReason "interrupted". When undeclared data-dir
	// content was present, LastRunStatus is "failed", LastRunFailureReason is
	// "unknown_content", and LastRunUnknownContent lists the omitted paths while
	// keeping the written bundle.
	LastRunStatus         string   `json:"last_run_status,omitempty"`
	LastRunError          string   `json:"last_run_error,omitempty"`
	LastRunFailureReason  string   `json:"last_run_failure_reason,omitempty"`
	LastRunUnknownContent []string `json:"last_run_unknown_content,omitempty"`
	// LastRunRetry and LastVerifyRetry say that the last run was the second try of an
	// interrupted one: there is no third (dr_interrupted.go).
	LastRunRetry    bool `json:"-"`
	LastVerifyRetry bool `json:"-"`
	// OffsiteLock is the offsite bucket's S3 Object Lock as the last scheduled copy
	// read it: "compliance", "governance", "no_default" (Object Lock without a
	// default retention), "none" or "unknown" (not readable). The engine's puts
	// carry no lock of their own, so only "compliance" keeps its copies from a
	// stolen server credential. Absent until a copy ran against this bucket.
	OffsiteLock string `json:"offsite_lock,omitempty"`
	// Since is when the engine seeded the default schedule (not shown by the API).
	Since string `json:"-"`
	// RequireDualControl reports the effective console restore gate. When armed,
	// a distinct administrator account must approve; two accounts need not be
	// two humans. CLI restore uses a declared-operator record, not this gate,
	// so estates requiring approval for every restore must also control host access.
	RequireDualControl bool `json:"require_dual_control_restore"`
	// DisarmAt is the persisted RFC3339 instant when a requested disarm takes effect.
	// Arming is immediate; disarming waits, remains visible and can be countermanded.
	// The server computes the instant; restart must not skip the delay.
	DisarmAt string `json:"dual_control_disarm_effective_at,omitempty"`
	// DisarmBy identifies the stable account requesting a disarm, not its credential.
	// After the delay, the gate still holds against that account and anonymous tokens.
	// It survives a spent DisarmAt and clears only on re-arming; the next disarm
	// records its requester again. Other administrators can restore after the delay.
	DisarmBy string `json:"dual_control_disarm_requested_by,omitempty"`
}

// since is the instant a schedule that never ran counts its cadences from: when the
// engine seeded it, or the zero time (the last day, as cron.DueSince reads it) for a
// schedule an earlier release stored or an administrator set.
func (d drSchedule) since() time.Time {
	t, err := time.Parse(time.RFC3339, d.Since)
	if err != nil {
		return time.Time{}
	}
	return t
}

// firstDueAfter is where a schedule that never ran starts counting: the instant the
// default was seeded, so the first tick after a fresh install does not take the
// period that passed before it. A seeding instant after now (a clock stepped back
// since) does not count, and the cron's own look-back applies, as before seeding was
// recorded.
func (d drSchedule) firstDueAfter(now time.Time) time.Time {
	if since := d.since(); !since.IsZero() && !since.After(now) {
		return since
	}
	return time.Time{}
}

// waitsForFirstBackup reports that a restore test has nothing to test yet because no
// scheduled backup was due so far. With a backup that was due and left no bundle, or with
// the backups off, it is false: the test then fails and says so.
func (d drSchedule) waitsForFirstBackup(now time.Time) bool {
	return d.Enabled && d.LastRun == "" && d.LastBundle == "" && d.noBackupDueBy(now)
}

// failedBeforeFirstBackup reports that the stored restore test is the failure that releases
// up to 1.0.5 recorded when waitsForFirstBackup holds. It is not a result: without it the
// test is due again and gets its own.
func (d drSchedule) failedBeforeFirstBackup() bool {
	if !d.Enabled || d.LastVerifyStatus != drJobFailed || d.LastVerifyError != drNoBackupToVerify {
		return false
	}
	at, err := time.Parse(time.RFC3339, d.LastVerify)
	if err != nil {
		return false
	}
	// A backup claimed at or before that test was due, whatever the cron says today.
	if run, err := time.Parse(time.RFC3339, d.LastRun); d.LastRun != "" && (err != nil || !run.After(at)) {
		return false
	}
	return d.noBackupDueBy(at)
}

// noBackupDueBy reports that a schedule that never ran had no backup due up to t.
func (d drSchedule) noBackupDueBy(t time.Time) bool {
	spec, err := cron.Parse(d.Cron)
	return err == nil && !spec.DueSince(d.firstDueAfter(t), t)
}

// setOffsite applies a saved offsite target; an empty bucket disables the copy.
// OffsiteLock describes the bucket last read, so another bucket or another host (the
// endpoint, or the region when no endpoint is set) clears it until the next copy
// reads that one.
func (d *drSchedule) setOffsite(o *drOffsite) {
	if o.Bucket == "" {
		o = nil
	}
	if o == nil || d.Offsite == nil || o.Endpoint != d.Offsite.Endpoint || o.Bucket != d.Offsite.Bucket ||
		(o.Endpoint == "" && o.Region != d.Offsite.Region) {
		d.OffsiteLock = ""
	}
	d.Offsite = o
}

// drDualControlDisarmDelay is the fixed cool-down before a restore-gate disarm.
// Making it configurable would create another way to weaken the same control.
const drDualControlDisarmDelay = time.Hour

// disarmInstant parses a pending disarm. An absent or unreadable instant leaves
// the gate armed while allowing a fresh request to replace the corrupt state.
func (d drSchedule) disarmInstant() (time.Time, bool) {
	if d.DisarmAt == "" {
		return time.Time{}, false
	}
	when, err := time.Parse(time.RFC3339, d.DisarmAt)
	if err != nil {
		return time.Time{}, false
	}
	return when, true
}

// dualControlArmed reports the estate-wide gate at now. An armed gate stays
// armed until a readable disarm with a recorded requester takes effect.
func (d drSchedule) dualControlArmed(now time.Time) bool {
	if !d.RequireDualControl {
		return false
	}
	when, ok := d.disarmInstant()
	if !ok {
		return true
	}
	if d.DisarmBy == "" {
		return true
	}
	return now.Before(when)
}

// disarmPending reports whether a READABLE disarm is recorded and has not yet
// taken effect.
func (d drSchedule) disarmPending(now time.Time) bool {
	when, ok := d.disarmInstant()
	return d.RequireDualControl && ok && now.Before(when)
}

// dualControlHoldsFor includes the estate-wide gate and the disarmer's account.
// An elapsed disarm frees other accounts, never its requester or an anonymous
// credential that cannot be distinguished from the requester. Credentials of
// the same account count as one party.
func (d drSchedule) dualControlHoldsFor(account string, now time.Time) bool {
	if d.dualControlArmed(now) {
		return true
	}
	if d.DisarmBy == "" {
		return false
	}
	return account == "" || account == d.DisarmBy
}

// scheduleSnapshot returns a copy of the current schedule under the lock.
func (ds *drService) scheduleSnapshot() drSchedule {
	ds.smu.Lock()
	defer ds.smu.Unlock()
	return *ds.schedule
}

// setSchedule mutates the schedule under the lock.
func (ds *drService) setSchedule(fn func(*drSchedule)) {
	ds.smu.Lock()
	defer ds.smu.Unlock()
	fn(ds.schedule)
}

// requireDualControlRestoreFor is requireDualControlRestore asked on behalf of a
// ACCOUNT. It is what the restore endpoint consults, because an elapsed disarm
// frees the estate without ever freeing the account that requested it
// (drSchedule.DisarmBy).
func (ds *drService) requireDualControlRestoreFor(account string, now time.Time) bool {
	ds.smu.Lock()
	defer ds.smu.Unlock()
	return ds.schedule.dualControlHoldsFor(account, now)
}

// pendingRestore records both the requester's stable account, used for the
// distinct-approver check, and its credential actor, retained in the audit trail.
type pendingRestore struct {
	RequestID     string                   `json:"request_id"`
	UploadID      string                   `json:"upload_id"`
	Initiator     string                   `json:"initiator"`
	InitiatorUser string                   `json:"initiator_user,omitempty"`
	CreatedAt     string                   `json:"created_at"`
	Postgres      *DRPostgresRestoreTarget `json:"postgres,omitempty"`
}

func newDRService(cfg DRConfig) *drService {
	// Without an operator passphrase file every install keeps its own recovery key on
	// the data volume, so it backs itself up unattended from the first start.
	autoRecoveryKey := cfg.PassphraseFile == "" && cfg.DataDir != ""
	if autoRecoveryKey {
		cfg.PassphraseFile = filepath.Join(cfg.DataDir, "dr-recovery.key")
	}
	if cfg.BackupDir == "" {
		cfg.BackupDir = filepath.Join(cfg.DataDir, "backups")
	}
	sweepBackupDirScratch(cfg.BackupDir)
	return &drService{
		cfg:             cfg,
		jobs:            newDRJobTracker(),
		autoRecoveryKey: autoRecoveryKey,
		schedule:        &drSchedule{},
		pending:         make(map[string]*pendingRestore),
		pendingDeletes:  make(map[string]*pendingDelete),
	}
}

// dual-control outcomes for a restore approval.
var (
	errNoPendingRestore = errors.New("no pending restore for this request — it may have expired or already run")
	// Accounts, rather than credentials or humans, are the compared parties.
	errSelfApprove = errors.New("dual-control: a restore must be requested and approved by two DIFFERENT user accounts; a second credential of the same account is the same requester")
	// An anonymous system token cannot be counted as a distinct account.
	errNoStableIdentity = errors.New("dual-control: a restore needs a stable user identity on both sides; a system token cannot request or approve one")
)

// registerPending stores the requester's stable account and credential actor.
func (ds *drService) registerPending(uploadID string, initiator auth.PersonRef, now string, target *DRPostgresRestoreTarget) *pendingRestore {
	pr := &pendingRestore{
		RequestID:     "drr_" + generateJobID()[4:],
		UploadID:      uploadID,
		Initiator:     initiator.Actor,
		InitiatorUser: initiator.User,
		CreatedAt:     now,
		Postgres:      target,
	}
	ds.pmu.Lock()
	ds.pending[pr.RequestID] = pr
	ds.pmu.Unlock()
	return pr
}

// approvePending requires a matching restore intent and a distinct stable
// approver account. Success consumes the intent; refusal leaves it pending.
// This establishes two accounts, not two humans.
func (ds *drService) approvePending(requestID, uploadID string, approver auth.PersonRef) (*pendingRestore, error) {
	ds.pmu.Lock()
	defer ds.pmu.Unlock()
	pr, ok := ds.pending[requestID]
	if !ok || pr.UploadID != uploadID {
		return nil, errNoPendingRestore
	}
	initiator := auth.PersonRef{User: pr.InitiatorUser, Actor: pr.Initiator}
	// Refuse unattributable parties rather than treating them as different accounts.
	switch ok, verdict := auth.TwoDistinctPeople(initiator, approver, auth.RefuseWhenUndetermined); {
	case ok:
		// two distinct accounts — consume the request
	case verdict == auth.PersonSame:
		return nil, errSelfApprove
	default:
		return nil, errNoStableIdentity
	}
	delete(ds.pending, requestID)
	return pr, nil
}

// dropPending forgets a restore request whose ledger entry could not be written.
func (ds *drService) dropPending(requestID string) {
	ds.pmu.Lock()
	delete(ds.pending, requestID)
	ds.pmu.Unlock()
}

// keepPending puts back a request whose approval could not be recorded.
func (ds *drService) keepPending(pr *pendingRestore) {
	ds.pmu.Lock()
	ds.pending[pr.RequestID] = pr
	ds.pmu.Unlock()
}

// pendingDelete is a backup delete the dual-control gate holds: the bundle stays
// until a distinct administrator account deletes it too.
type pendingDelete struct {
	RequestID     string
	BackupID      string
	Initiator     string
	InitiatorUser string
	CreatedAt     string
}

// holdDelete records person's delete of backupID under the gate. It returns ok
// when a distinct account had already asked for the same delete, so this one
// completes it; otherwise the pending request (created reports whether this call
// made it). Credentials of one account count as one party.
func (ds *drService) holdDelete(backupID string, person auth.PersonRef, now string) (pd *pendingDelete, created, ok bool) {
	ds.pmu.Lock()
	defer ds.pmu.Unlock()
	if pd := ds.pendingDeletes[backupID]; pd != nil {
		initiator := auth.PersonRef{User: pd.InitiatorUser, Actor: pd.Initiator}
		if distinct, _ := auth.TwoDistinctPeople(initiator, person, auth.RefuseWhenUndetermined); distinct {
			return pd, false, true
		}
		return pd, false, false
	}
	pd = &pendingDelete{
		RequestID:     "drd_" + generateJobID()[4:],
		BackupID:      backupID,
		Initiator:     person.Actor,
		InitiatorUser: person.User,
		CreatedAt:     now,
	}
	ds.pendingDeletes[backupID] = pd
	return pd, true, false
}

// heldDelete is the pending delete of backupID, or nil.
func (ds *drService) heldDelete(backupID string) *pendingDelete {
	ds.pmu.Lock()
	defer ds.pmu.Unlock()
	return ds.pendingDeletes[backupID]
}

// dropHeldDelete forgets the pending delete of backupID if it is still requestID, or
// whichever it is when requestID is empty.
func (ds *drService) dropHeldDelete(backupID, requestID string) {
	ds.pmu.Lock()
	defer ds.pmu.Unlock()
	if pd := ds.pendingDeletes[backupID]; pd != nil && (requestID == "" || pd.RequestID == requestID) {
		delete(ds.pendingDeletes, backupID)
	}
}

func (ds *drService) ensureBackupDir() error {
	pin, err := ds.openBackupDirectory()
	if err != nil {
		return err
	}
	return pin.Close()
}

// minDRPassphraseLen is the creation floor in runes for encrypted bundles.
// Restore accepts legacy shorter passphrases so existing bundles remain recoverable.
const minDRPassphraseLen = 12

// drPassphraseFloorError returns a client-facing message when the passphrase is
// under the floor, or "" when it passes. Empty stays the caller's own "required"
// error so the two failure modes read distinctly.
func drPassphraseFloorError(passphrase string) string {
	if passphrase != "" && utf8.RuneCountInString(passphrase) < minDRPassphraseLen {
		return fmt.Sprintf("passphrase must be at least %d characters", minDRPassphraseLen)
	}
	return ""
}

// ---------- request/response types ----------

type triggerBackupRequest struct {
	Notes      string `json:"notes"`
	Passphrase string `json:"passphrase"`
}

type triggerBackupResponse struct {
	JobID string `json:"job_id"`
}

type backupListItem struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	SizeBytes   int64  `json:"size_bytes"`
	CreatedAt   string `json:"created_at"`
	EngineKind  string `json:"engine"`
	Version     string `json:"engine_version,omitempty"`
	TenantCount int    `json:"tenant_count"`
	Notes       string `json:"notes,omitempty"`
	// DurationMS is how long the backup took to prepare, from the bundle's manifest.
	DurationMS int64 `json:"duration_ms,omitempty"`
	// DeleteRequestedBy is the administrator whose delete of this backup the
	// dual-control gate holds for a second account; empty when none is pending.
	DeleteRequestedBy string `json:"delete_requested_by,omitempty"`
}

type restoreUploadResponse struct {
	UploadID string       `json:"upload_id"`
	Manifest *dr.Manifest `json:"manifest"`
	Filename string       `json:"filename"`
}

// DRPostgresRestoreTarget carries references only, never inline credentials.
type DRPostgresRestoreTarget struct {
	DSNRef        string `json:"dsn_ref"`
	OwnerDSNRef   string `json:"owner_dsn_ref,omitempty"`
	AdminDSNRef   string `json:"admin_dsn_ref"`
	ScratchDSNRef string `json:"scratch_dsn_ref"`
}

type restoreApplyRequest struct {
	Postgres   *DRPostgresRestoreTarget `json:"postgres,omitempty"`
	Passphrase string                   `json:"passphrase"`
}

// restoreApplyResponse is the apply outcome: a job id (single-actor path) OR an
// awaiting-approval request id (dual-control path).
type restoreApplyResponse struct {
	JobID            string `json:"job_id,omitempty"`
	AwaitingApproval bool   `json:"awaiting_approval,omitempty"`
	RequestID        string `json:"request_id,omitempty"`
	Initiator        string `json:"initiator,omitempty"`
}

// restoreApproveRequest is the second approver's confirmation under dual-control.
type restoreApproveRequest struct {
	RequestID  string `json:"request_id"`
	Passphrase string `json:"passphrase"`
}

// drScheduleRequest preserves the gate when RequireDualControl is omitted.
// The server owns the disarm instant and run bookkeeping.
type drScheduleRequest struct {
	LocalTarget        *string    `json:"local_target"`
	VerifyCron         *string    `json:"verify_cron"`
	RPOHours           *int       `json:"rpo_hours"`
	RTOMinutes         *int       `json:"rto_minutes"`
	Offsite            *drOffsite `json:"offsite"`
	Enabled            bool       `json:"enabled"`
	Cron               string     `json:"cron"`
	Retain             int        `json:"retain_days"`
	RequireDualControl *bool      `json:"require_dual_control_restore"`

	// Accept read-modify-write round trips, but ignore server-owned fields.
	// A client must not choose an earlier disarm instant or another requester.
	IgnoredDisarmAt             string   `json:"dual_control_disarm_effective_at"`
	IgnoredDisarmBy             string   `json:"dual_control_disarm_requested_by"`
	IgnoredLastRun              string   `json:"last_run"`
	IgnoredNextRun              string   `json:"next_run"`
	IgnoredLastRunStatus        string   `json:"last_run_status"`
	IgnoredLastRunError         string   `json:"last_run_error"`
	IgnoredLastRunFailureReason string   `json:"last_run_failure_reason"`
	IgnoredLastRunUnknown       []string `json:"last_run_unknown_content"`
	IgnoredOffsiteLock          string   `json:"offsite_lock"`
	IgnoredLastVerify           string   `json:"last_verify"`
	IgnoredLastVerifyStatus     string   `json:"last_verify_status"`
	IgnoredLastVerifyError      string   `json:"last_verify_error"`
	IgnoredLastVerifyFailure    string   `json:"last_verify_failure_reason"`
	IgnoredLastBackup           string   `json:"last_backup"`
	IgnoredBackupAge            *int64   `json:"backup_age_seconds"`
	IgnoredRPOExceeded          *bool    `json:"rpo_exceeded"`
	IgnoredRTOExceeded          *bool    `json:"rto_exceeded"`
	IgnoredLastVerifyRTO        int64    `json:"last_verify_rto_ms"`
	IgnoredLastVerifyBundle     string   `json:"last_verify_bundle"`
	IgnoredLastVerifyUnknown    []string `json:"last_verify_unknown_content"`
	IgnoredTargetFree           *uint64  `json:"target_free_bytes"`
}

// ---------- handlers ----------

var errDRUnavailable = fmt.Errorf("dr service unavailable")

func (s *Server) handleTriggerBackup(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	if s.drSvc == nil {
		s.writeError(w, r, errDRUnavailable)
		return
	}

	var req triggerBackupRequest
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid request body"))
		return
	}
	if req.Passphrase == "" {
		s.badRequest(w, r, "passphrase is required")
		return
	}
	if msg := drPassphraseFloorError(req.Passphrase); msg != "" {
		s.badRequest(w, r, msg)
		return
	}

	if err := s.drSvc.ensureBackupDir(); err != nil {
		s.writeError(w, r, fmt.Errorf("backup dir: %w", err))
		return
	}

	job := s.drSvc.jobs.create(drJobBackup, req.Notes)
	s.drSvc.jobs.update(job.ID, func(j *drJob) { j.startedBy = &p })
	// Who started which backup is recorded before it starts; a backup nobody can
	// be named for does not start.
	if err := s.auditDRBackup(r.Context(), p, "dr.backup.started", map[string]any{"job": job.ID}); err != nil {
		s.drSvc.jobs.update(job.ID, func(j *drJob) {
			j.Status = drJobFailed
			j.Error = "the ledger entry for this backup could not be written; nothing was backed up"
			j.DoneAt = time.Now().UTC().Format(time.RFC3339)
		})
		s.writeError(w, r, err)
		return
	}

	// The detached job must survive cancellation when the 202 response completes.
	go s.runBackup(context.WithoutCancel(r.Context()), job.ID, req.Passphrase, req.Notes, p.Actor())

	writeJSON(w, http.StatusAccepted, triggerBackupResponse{JobID: job.ID})
}

// recordCLIBackupRequest is what `olivares dr backup` sends the engine that serves its data
// directory: the bundle it wrote and how many stored values it read to mask them.
type recordCLIBackupRequest struct {
	Bundle            string `json:"bundle"`
	SecretValuesRead  *int   `json:"secret_values_read"`
	SecretValuesShort int    `json:"secret_values_short"`
	// DataTreesLeftOut names each data tree the backup left out: no store key was in effect.
	DataTreesLeftOut []string `json:"data_trees_left_out"`
}

type recordCLIBackupResponse struct {
	Seq int64 `json:"seq"`
}

// maxCLIBackupName bounds the bundle name a CLI backup records: a file name, not a payload.
const maxCLIBackupName = 255

// handleRecordCLIBackup records a backup the CLI took beside the engine, as its one ledger
// entry: the calling account, the bundle's file name and the count of stored values read for
// masking, never a name or a value. The CLI writes nothing to a store a serving engine holds;
// recordCLIBackupMeta is what a CLI backup's entry records: never a name or a value.
func recordCLIBackupMeta(bundle string, valuesRead, valuesShort int, treesLeftOut []string) map[string]any {
	meta := map[string]any{"bundle": bundle, "secret_values_read": valuesRead, "secret_values_short": valuesShort, "via": "cli"}
	if len(treesLeftOut) > 0 {
		meta["data_trees_left_out"] = treesLeftOut
	}
	return meta
}

// maxCLIBackupTrees bounds the data trees a CLI backup names as left out.
const maxCLIBackupTrees = 32

// dataTreeNamesOK reports whether names are data trees' names: at most maxCLIBackupTrees, each
// a name of letters, digits, dots, dashes and underscores, never a path.
func dataTreeNamesOK(names []string) bool {
	if len(names) > maxCLIBackupTrees {
		return false
	}
	for _, n := range names {
		if n == "" || len(n) > 64 || n == "." || n == ".." {
			return false
		}
		for _, c := range n {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') { //nolint:staticcheck // QF1001: the positive disjunction names the characters a tree name may hold
				return false
			}
		}
	}
	return true
}

// it records here, and refuses its backup when this fails.
func (s *Server) handleRecordCLIBackup(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if s.drSvc == nil {
		s.writeError(w, r, errDRUnavailable)
		return
	}
	var req recordCLIBackupRequest
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid request body"))
		return
	}
	bundle := strings.TrimSpace(req.Bundle)
	if bundle == "" || len(bundle) > maxCLIBackupName || bundle != filepath.Base(bundle) || strings.ContainsAny(bundle, "/\\\x00\n\r") {
		s.badRequest(w, r, "bundle must be the backup's file name")
		return
	}
	if req.SecretValuesRead == nil || *req.SecretValuesRead < 0 || req.SecretValuesShort < 0 {
		s.badRequest(w, r, "secret_values_read must be the number of stored values the backup read, and secret_values_short the number it could not mask (0 or more)")
		return
	}
	if !dataTreeNamesOK(req.DataTreesLeftOut) {
		s.badRequest(w, r, "data_trees_left_out must name each data tree the backup left out by its name, never a path")
		return
	}
	p := mc.Principal
	var seq int64
	err := s.st.Mutate(r.Context(), model.SystemTenantID, func(sc store.Scope) error {
		event, err := sc.Audit().Append(r.Context(), model.AuditDraft{
			Actor: p.Actor(), ActorKind: p.ActorKind(), Action: "dr.backup.created",
			TargetKind: model.Kind("core.dr_backup"),
			Meta:       recordCLIBackupMeta(bundle, *req.SecretValuesRead, req.SecretValuesShort, req.DataTreesLeftOut),
		})
		if err != nil {
			return err
		}
		if event.Seq == 0 {
			return store.ErrAuditSpoolFull
		}
		seq = event.Seq
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, recordCLIBackupResponse{Seq: seq})
}

func (s *Server) runBackup(ctx context.Context, jobID, passphrase, notes, actor string) {
	svc := s.drSvc
	started := time.Now()
	// Deferred before any cleanup below, so it runs after all of it: a client that reads a terminal
	// status finds no snapshot or scratch file left in the backup directory. Failure is the default, so a
	// panic publishes failed, never completed; only the success path clears it.
	failure := fmt.Errorf("backup stopped before the bundle was written")
	var bundleID, bundleFile string
	var unknown, notCarried []string
	defer func() {
		if failure != nil {
			svc.jobs.update(jobID, func(j *drJob) {
				j.Status = drJobFailed
				j.Error = failure.Error()
				j.DoneAt = time.Now().UTC().Format(time.RFC3339)
			})
			s.log.Error("dr: backup failed", "job", jobID, "err", failure)
			return
		}
		svc.jobs.update(jobID, func(j *drJob) {
			j.Status = drJobCompleted
			if len(unknown) > 0 {
				j.Status = drJobFailed
				j.FailureReason = drFailureUnknownContent
				j.UnknownContent = unknown
				j.Error = fmt.Sprintf("the bundle was written and kept (%s), but it does not carry undeclared content of the data directory: %s",
					bundleID, strings.Join(unknown, ", "))
			}
			j.Phase = "complete"
			j.Progress = 100
			j.BundlePath = bundleFile
			j.BundleID = bundleID
			j.notCarried = notCarried
			j.DoneAt = time.Now().UTC().Format(time.RFC3339)
		})
		if len(unknown) > 0 {
			s.log.Warn("dr: backup failed (unknown_content): bundle written and kept without undeclared content of the data directory",
				"job", jobID, "bundle", bundleID, "actor", actor, "paths", unknown)
			return
		}
		s.log.Info("dr: backup completed", "job", jobID, "bundle", bundleID, "actor", actor)
	}()
	update := func(phase string, progress int) {
		svc.jobs.update(jobID, func(j *drJob) {
			j.Status = drJobRunning
			j.Phase = phase
			j.Progress = progress
		})
	}

	fail := func(err error) {
		if err != nil {
			failure = err
		}
	}

	pin, err := svc.openBackupDirectory()
	if err != nil {
		fail(err)
		return
	}
	defer pin.Close()
	backupDir := pin.Path
	update("preparing", 5)

	cipher, err := dr.NewPassphraseCipher([]byte(passphrase))
	if err != nil {
		fail(err)
		return
	}

	update("scanning_keys", 10)

	dataDir := svc.cfg.DataDir
	var sealedKeys map[string][]byte
	var keyRefs []dr.KeyRef
	var sealerProbes []dr.SealerProbe
	if svc.cfg.SealKeys != nil {
		sealedKeys, keyRefs, sealerProbes, err = svc.cfg.SealKeys(cipher)
		if err != nil {
			fail(fmt.Errorf("seal installation custody: %w", err))
			return
		}
	} else {
		sealedKeys = make(map[string][]byte)
		keyFiles, err := filepath.Glob(filepath.Join(dataDir, "*-signing.key"))
		if err != nil {
			fail(fmt.Errorf("scan keys: %w", err))
			return
		}

		for _, kf := range keyFiles {
			raw, err := os.ReadFile(kf)
			if err != nil {
				fail(fmt.Errorf("read key %s: %w", filepath.Base(kf), err))
				return
			}
			name := filepath.Base(kf)
			bundlePath := "keys/" + name + ".enc"
			sealed, err := cipher.Seal(raw)
			if err != nil {
				fail(fmt.Errorf("seal key %s: %w", name, err))
				return
			}
			sealedKeys[bundlePath] = sealed
			fp, _ := dr.PubFingerprintFromSigningKey(raw)
			role := dr.RoleOther
			if strings.HasPrefix(name, "audit") {
				role = dr.RoleAudit
			} else if strings.HasPrefix(name, "catalog") {
				role = dr.RoleCatalog
			}
			keyRefs = append(keyRefs, dr.KeyRef{
				File: bundlePath, Name: name, Role: role, PubSHA256: fp,
			})
		}
	}

	var licenseCustody *dr.LicenseCustody
	var licenseLeft []dr.NotIncluded
	if svc.cfg.SealLicense != nil {
		var licenseSealed map[string][]byte
		licenseSealed, licenseCustody, licenseLeft, err = svc.cfg.SealLicense(cipher)
		if err != nil {
			fail(fmt.Errorf("seal the license: %w", err))
			return
		}
		for file, blob := range licenseSealed {
			sealedKeys[file] = blob
		}
	}

	// The bundle attests its own tip: one signed checkpoint per tenant
	// before the snapshot, as the scheduler signs them, so a ledger restored from it
	// verifies under `audit verify --strict` even when the scheduler never fired
	// here. A checkpoint that cannot be signed does not stop the backup: the
	// manifest then records those tenants as unattested.
	if s.signer == nil {
		s.log.Warn("dr: no checkpoint signer; the bundle records its tenants as unattested", "job", jobID)
	} else if err := s.signer.CheckpointAll(ctx, s.st); err != nil {
		s.log.Warn("dr: the backup could not sign a checkpoint first; the bundle records the tenants it misses as unattested", "job", jobID, "err", err)
	}

	update("snapshot", 25)

	var snapshotPath string
	var ss dr.StoreSnapshot
	var validateSnapshot func() error
	tipMatch := dr.TipExact

	if svc.cfg.EngineKind == "sqlite" {
		dbPath := filepath.Join(dataDir, "olivares.db")
		snapshotPath = filepath.Join(backupDir, fmt.Sprintf("snapshot-%s.db", jobID))
		if err := dr.SnapshotSQLite(ctx, dbPath, snapshotPath); err != nil {
			fail(fmt.Errorf("snapshot: %w", err))
			return
		}
		defer func() { _ = os.Remove(snapshotPath) }()

		hash, size, err := dr.FileSHA256(snapshotPath)
		if err != nil {
			fail(fmt.Errorf("digest snapshot: %w", err))
			return
		}
		ss = dr.StoreSnapshot{
			Method:    dr.MethodVacuumInto,
			File:      "store/olivares.db",
			SizeBytes: size,
			SHA256:    hash,
		}
	} else if svc.cfg.EngineKind == "postgres" && svc.cfg.PostgresSnapshot != nil {
		snapshotPath = filepath.Join(backupDir, fmt.Sprintf("snapshot-%s.pgcustom", jobID))
		defer func() { _ = os.Remove(snapshotPath) }()
		snapshot, err := svc.cfg.PostgresSnapshot(ctx, snapshotPath)
		if err != nil {
			fail(fmt.Errorf("snapshot: %w", err))
			return
		}
		if snapshot.Validate == nil {
			fail(fmt.Errorf("PostgreSQL snapshot has no payload verification"))
			return
		}
		ss, validateSnapshot = snapshot.Store, snapshot.Validate
		// The native dump and the manifest read the live store separately.
		tipMatch = dr.TipAdvisory
	} else {
		fail(fmt.Errorf("engine %q not supported for web backup (use CLI for postgres)", svc.cfg.EngineKind))
		return
	}

	update("manifest", 50)

	eventPub := s.signer.PublicKey()
	cpVerifier, unread, err := checkpointKeys(ctx, s.signer)
	if err == nil && svc.cfg.EngineKind == "postgres" {
		err = unread
	}
	if err != nil {
		fail(fmt.Errorf("checkpoint verifier: %w", err))
		return
	}

	manifestStore := s.st
	if svc.cfg.EngineKind == "sqlite" {
		scr, err := dr.MakeScratchAt(backupDir, drManifestScratchPrefix)
		if err != nil {
			fail(fmt.Errorf("stage snapshot manifest: %w", err))
			return
		}
		defer scr.Remove()
		scratch, err := openScratchSnapshot(ctx, snapshotPath, scr.Dir, s.signer, svc.cfg.RegisterSchema)
		if err != nil {
			fail(fmt.Errorf("open snapshot to build manifest: %w", err))
			return
		}
		defer func() { _ = scratch.Close() }()
		// TipExact describes the bundled snapshot, even while live requests append.
		manifestStore = scratch
	}
	manifest, err := dr.BuildManifest(ctx, manifestStore, eventPub, cpVerifier, dr.BuildOptions{
		EngineKind: svc.cfg.EngineKind,
		Version:    s.version,
		Edition:    svc.cfg.Edition,
		Store:      ss,
		Keys:       keyRefs,
		PriorKeys:  s.signer.PriorKeys(),
		TipMatch:   tipMatch,
		Now:        time.Now().UTC(),
		Notes:      notes + " [via console by " + actor + "]",
	})
	if err != nil {
		fail(fmt.Errorf("build manifest: %w", err))
		return
	}
	manifest.SealerProbes = sealerProbes
	manifest.License = licenseCustody

	// A key service that does not answer does not cost the backup: the bundle carries the
	// ledger, says which part nobody verified, and a restore verifies it.
	var unverified []string
	for i := range manifest.Tenants {
		tip := &manifest.Tenants[i]
		if tip.VerifiedAtBackup {
			continue
		}
		if unread != nil && (strings.HasPrefix(tip.VerifyReason, "checkpoints:") || tip.VerifyReason == "events:"+audit.ReasonKeyRotationSig) {
			tip.VerifyReason = "checkpoints:" + audit.ReasonCheckpointKeyUnavailable
		}
		unverified = append(unverified, fmt.Sprintf("%s (%s)", tip.Tenant, tip.VerifyReason))
	}
	if svc.cfg.EngineKind == "postgres" {
		for _, tip := range manifest.Tenants {
			if !tip.VerifiedAtBackup {
				fail(fmt.Errorf("backup refused: unverified tenant %s (%s); repair the ledger before creating a backup", tip.Tenant, tip.VerifyReason))
				return
			}
		}
	}

	// The files the database does not hold, sealed beside the snapshot.
	var trees []*dr.PackedTree
	var notIncluded []dr.NotIncluded
	var masking dr.Masking
	if svc.cfg.TreeSources != nil {
		update("files", 60)
		sources, left, masked, err := svc.cfg.TreeSources(ctx, snapshotPath, keyRefs, licenseCustody)
		masking = masked
		manifest.Masking = &masking
		if err != nil {
			fail(fmt.Errorf("list the files to back up: %w", err))
			return
		}
		packed, missing, err := dr.CollectTreesWith(cipher, sources, backupDir, svc.cfg.PackTree)
		if err != nil {
			fail(fmt.Errorf("back up the files: %w", err))
			return
		}
		trees, notIncluded = packed, append(left, missing...)
		defer func() {
			for _, p := range packed {
				p.Remove()
			}
		}()
	}
	if svc.cfg.HostTrees != nil {
		scr, err := dr.MakeScratchAt(backupDir, drHostTreesScratchPrefix)
		if err != nil {
			fail(fmt.Errorf("stage the host files to back up: %w", err))
			return
		}
		defer scr.Remove()
		scratch := scr.Dir
		sources, left, err := svc.cfg.HostTrees(ctx, scratch)
		if err != nil {
			fail(fmt.Errorf("list the host files to back up: %w", err))
			return
		}
		packed, missing, err := dr.CollectTreesWith(cipher, sources, backupDir, svc.cfg.PackTree)
		if err != nil {
			fail(fmt.Errorf("back up the host files: %w", err))
			return
		}
		defer func() {
			for _, p := range packed {
				p.Remove()
			}
		}()
		trees = append(trees, packed...)
		notIncluded = append(notIncluded, append(left, missing...)...)
	}
	notIncluded = dr.UniqueNotIncluded(licenseCustody.DropCarried(append(notIncluded, licenseLeft...)))
	getenv := svc.cfg.Getenv
	if getenv == nil {
		getenv = envconfig.Get
	}
	notCarried = append(dr.SealerKeysNotCarried(dataDir, notIncluded, getenv), masking.DataTreesLeftOut...)
	manifest.DurationMS = time.Since(started).Milliseconds()

	update("bundle", 70)

	ts := time.Now().UTC().Format("20060102-150405")
	bundleName := fmt.Sprintf("olivares-%s-%s.drbundle", ts, svc.cfg.EngineKind)
	bundlePath := filepath.Join(backupDir, bundleName)

	if validateSnapshot != nil {
		if err := validateSnapshot(); err != nil {
			fail(err)
			return
		}
	}
	// Keep incomplete output out of the backup list and final download path.
	f, err := os.CreateTemp(backupDir, ".backup-*")
	if err != nil {
		fail(fmt.Errorf("create bundle: %w", err))
		return
	}

	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}()

	if err := dr.WriteAuthenticatedBundle(f, dr.BundleInput{
		Manifest:     manifest,
		KEK:          cipher.Params(),
		SnapshotPath: snapshotPath,
		SealedKeys:   sealedKeys,
		Trees:        trees,
		NotIncluded:  notIncluded,
	}, cipher); err != nil {
		fail(fmt.Errorf("write bundle: %w", err))
		return
	}
	// On the disk before it has its name: a backup that is listed is a backup a power cut left.
	if err := secure.SyncFile(f); err != nil {
		fail(fmt.Errorf("flush bundle: %w", err))
		return
	}
	if err := f.Close(); err != nil {
		fail(fmt.Errorf("close bundle: %w", err))
		return
	}

	// A scheduled backup belongs to the leader. A node that was frozen and lost its leadership
	// meanwhile learns it here, before it publishes one the new leader may already be taking.
	if actor == drScheduleActor {
		if err := s.stillLeading(ctx); err != nil {
			fail(fmt.Errorf("no bundle was published: %w", err))
			return
		}
	}

	// A backup is one audited act: its entry names who took it, the bundle, and how many stored
	// values it read to mask them. It is written before the bundle is published; a backup whose
	// entry cannot be written publishes nothing.
	if err := s.recordDRBackupCreated(ctx, jobID, bundleName, masking, actor); err != nil {
		fail(fmt.Errorf("the ledger entry for this backup could not be written; no bundle was published: %w", err))
		return
	}
	if err := os.Rename(f.Name(), bundlePath); err != nil {
		fail(fmt.Errorf("publish bundle: %w", err))
		return
	}
	if err := secure.SyncDir(backupDir); err != nil && !errors.Is(err, fs.ErrPermission) {
		fail(fmt.Errorf("publish bundle: %w", err))
		return
	}

	update("complete", 100)
	if len(unverified) > 0 {
		s.log.Warn("dr: the backup carries ledgers that did not verify when it was taken", "job", jobID, "bundle", bundleName, "ledgers", unverified, "key_service", unread)
		svc.jobs.update(jobID, func(j *drJob) {
			if j.Notes != "" {
				j.Notes += ". "
			}
			j.Notes += "Warning: the ledger of these tenants did not verify when this backup was taken, and a restore of it verifies them again before it changes anything: " + strings.Join(unverified, ", ")
		})
	}
	for _, n := range manifest.UnknownContent() {
		unknown = append(unknown, n.Path)
	}
	failure, bundleID, bundleFile = nil, bundleName, filepath.Join(pin.Target, bundleName)
}

type bundleFile struct {
	dir   string
	entry os.DirEntry
}

// listBundleFiles returns each backup bundle once; an earlier directory wins.
func listBundleFiles(dirs []string) ([]bundleFile, error) {
	var files []bundleFile
	seen := map[string]bool{}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if seen[e.Name()] {
				continue
			}
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".drbundle") {
				continue
			}
			seen[e.Name()] = true
			files = append(files, bundleFile{dir: dir, entry: e})
		}
	}
	return files, nil
}

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if s.drSvc == nil {
		s.writeError(w, r, errDRUnavailable)
		return
	}

	files, err := listBundleFiles(s.drSvc.backupReadDirectories())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	var items JSONArray[backupListItem]
	for _, f := range files {
		info, err := f.entry.Info()
		if err != nil {
			continue
		}
		item := backupListItem{
			ID:        f.entry.Name(),
			Filename:  f.entry.Name(),
			SizeBytes: info.Size(),
			CreatedAt: info.ModTime().UTC().Format(time.RFC3339),
		}

		manifest := s.inspectBundle(filepath.Join(f.dir, f.entry.Name()), false)
		if manifest != nil {
			item.CreatedAt = manifest.CreatedAt
			item.EngineKind = manifest.EngineKind
			item.Version = manifest.Version
			item.TenantCount = len(manifest.Tenants)
			item.Notes = manifest.Notes
			item.DurationMS = manifest.DurationMS
		}
		if pd := s.drSvc.heldDelete(item.ID); pd != nil {
			item.DeleteRequestedBy = pd.Initiator
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].CreatedAt > items[j].CreatedAt
	})

	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// inspectBundle reads the manifest of the bundle at path and writes nothing. With whole
// it reads the whole bundle and refuses a damaged one, as an extraction would; the
// Backups list reads only the manifest, the bundle's first entry (dr.ReadBundleManifest).
func (s *Server) inspectBundle(path string, whole bool) *dr.Manifest {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	m, err := dr.ReadBundleManifest(f, whole)
	if err != nil {
		return nil
	}
	return m
}

func (s *Server) handleGetBackup(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if s.drSvc == nil {
		s.writeError(w, r, errDRUnavailable)
		return
	}

	id := chi.URLParam(r, "id")
	if id == "" || strings.Contains(id, "/") || strings.Contains(id, "..") {
		s.badRequest(w, r, "invalid backup id")
		return
	}

	bundlePath := s.drSvc.bundlePath(id)
	manifest := s.inspectBundle(bundlePath, true)
	if manifest == nil {
		s.writeError(w, r, fmt.Errorf("not found: %w", errBadRequest))
		return
	}

	info, err := os.Stat(bundlePath)
	if err != nil {
		s.writeError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":         id,
		"filename":   id,
		"size_bytes": info.Size(),
		"manifest":   manifest,
	})
}

// handleDownloadBackup hands out a whole server's backup, so it asks for the
// deployment's administrative step-up (an API token never meets it) and records
// who took which bundle in the system ledger before the first byte leaves.
func (s *Server) handleDownloadBackup(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	if s.drSvc == nil {
		s.writeError(w, r, errDRUnavailable)
		return
	}

	id := chi.URLParam(r, "id")
	if id == "" || strings.Contains(id, "/") || strings.Contains(id, "..") {
		s.badRequest(w, r, "invalid backup id")
		return
	}
	if !s.requireStepUp(w, r, p) {
		return
	}

	bundlePath := s.drSvc.bundlePath(id)
	f, err := os.Open(bundlePath)
	if err != nil {
		if os.IsNotExist(err) {
			s.writeError(w, r, fmt.Errorf("not found: %w", errBadRequest))
			return
		}
		s.writeError(w, r, err)
		return
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := s.auditDRBackup(r.Context(), p, "dr.backup.downloaded", map[string]any{"bundle": id, "size_bytes": info.Size()}); err != nil {
		s.writeError(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, id))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

// handleDeleteBackup removes a backup bundle: a recovery point that nothing keeps
// a copy of here. It asks for the deployment's administrative step-up (an API
// token never meets it), and with the dual-control gate holding for the caller it
// is held until a distinct administrator account deletes the same backup, as a
// restore is held until a distinct account approves it. Each request and each
// delete is recorded in the system ledger with the bundle and the accounts.
func (s *Server) handleDeleteBackup(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	if s.drSvc == nil {
		s.writeError(w, r, errDRUnavailable)
		return
	}

	id := chi.URLParam(r, "id")
	if id == "" || strings.Contains(id, "/") || strings.Contains(id, "..") {
		s.badRequest(w, r, "invalid backup id")
		return
	}
	if !s.requireStepUp(w, r, p) {
		return
	}

	bundlePath := s.drSvc.bundlePath(id)
	if target := s.drSvc.scheduleSnapshot().LocalTarget; target != "" && filepath.Dir(bundlePath) == target {
		pin, err := pinDRBackupDirectory(target, true)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		defer pin.Close()
		bundlePath = filepath.Join(pin.Path, id)
	}
	if _, err := os.Stat(bundlePath); os.IsNotExist(err) {
		s.writeError(w, r, fmt.Errorf("not found: %w", errBadRequest))
		return
	}

	meta := map[string]any{"bundle": id}
	person := auth.PersonRefOf(p)
	now := s.clock.Now().Time().UTC()
	if s.drSvc.requireDualControlRestoreFor(person.User, now) {
		if !person.Stable() {
			s.forbidden(w, r, errNoStableIdentity.Error())
			return
		}
		pd, created, ok := s.drSvc.holdDelete(id, person, now.Format(time.RFC3339))
		if !ok {
			if created {
				if err := s.auditDRBackup(r.Context(), p, "dr.backup.delete_requested", map[string]any{"bundle": id, "request_id": pd.RequestID}); err != nil {
					s.drSvc.dropHeldDelete(id, pd.RequestID)
					s.writeError(w, r, err)
					return
				}
			}
			s.log.Info("dr: backup delete requested — awaiting a second administrator account (dual-control)",
				"request", pd.RequestID, "backup", id, "initiator", pd.Initiator, "initiator_user", pd.InitiatorUser)
			writeJSON(w, http.StatusAccepted, restoreApplyResponse{AwaitingApproval: true, RequestID: pd.RequestID, Initiator: pd.Initiator})
			return
		}
		meta["request_id"], meta["requested_by"] = pd.RequestID, pd.Initiator
	}

	if err := s.removeBackupRecorded(r.Context(), p, bundlePath, meta); err != nil {
		s.writeError(w, r, err)
		return
	}
	// A held request for this bundle is spent, whoever deleted it: a second account,
	// or an account the gate no longer holds once a disarm took effect.
	s.drSvc.dropHeldDelete(id, "")

	s.log.Info("dr: backup deleted", "id", id, "actor", p.Actor())
	w.WriteHeader(http.StatusNoContent)
}

// removeBackupRecorded deletes a bundle so that the ledger and the disk agree: the
// bundle is moved aside first, the delete is recorded, and only then is the file
// removed. A record that cannot be written puts the bundle back.
func (s *Server) removeBackupRecorded(ctx context.Context, p auth.Principal, bundlePath string, meta map[string]any) error {
	aside := filepath.Join(filepath.Dir(bundlePath), "."+filepath.Base(bundlePath)+".deleting")
	if err := os.Rename(bundlePath, aside); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("not found: %w", errBadRequest)
		}
		return err
	}
	if err := s.auditDRBackup(ctx, p, "dr.backup.deleted", meta); err != nil {
		if rerr := os.Rename(aside, bundlePath); rerr != nil {
			s.log.Error("dr: a backup whose delete could not be recorded could not be put back", "bundle", bundlePath, "aside", aside, "err", rerr)
		}
		return err
	}
	if err := os.Remove(aside); err != nil {
		s.log.Warn("dr: a deleted backup is still on disk under its aside name", "aside", aside, "err", err)
	}
	return nil
}

// restoreInterruptedDeletes puts back every bundle a delete moved aside and did not
// finish: a stop after the move, before or after the ledger entry, or a remove that
// failed, would otherwise leave it on disk under a name the list, retention and
// restore do not see. The ledger may already hold the delete; a second delete records
// again. Called once at start, before any request.
func (ds *drService) restoreInterruptedDeletes(log *slog.Logger) {
	for _, dir := range ds.backupReadDirectories() {
		asides, err := filepath.Glob(filepath.Join(dir, ".*.drbundle.deleting"))
		if err != nil {
			continue
		}
		for _, aside := range asides {
			bundle := filepath.Join(dir, strings.TrimSuffix(strings.TrimPrefix(filepath.Base(aside), "."), ".deleting"))
			if _, err := os.Lstat(bundle); err == nil {
				log.Warn("dr: a bundle a delete that did not finish moved aside is left aside: a bundle of that name exists", "aside", aside)
				continue
			}
			if err := os.Rename(aside, bundle); err != nil {
				log.Error("dr: a bundle a delete that did not finish moved aside could not be put back", "aside", aside, "err", err)
				continue
			}
			log.Warn("dr: put back a bundle whose delete did not finish; the ledger may already record the delete", "bundle", bundle)
		}
	}
}

// recordDRBackupCreated appends the one entry of a backup the engine took: by the account that
// started it from the console, or by the system actor that ran it (the scheduler, a startup
// workflow).
func (s *Server) recordDRBackupCreated(ctx context.Context, jobID, bundle string, masking dr.Masking, actor string) error {
	meta := map[string]any{"job": jobID, "bundle": bundle, "secret_values_read": masking.SecretValuesRead, "secret_values_short": masking.SecretValuesShort}
	if len(masking.DataTreesLeftOut) > 0 {
		meta["data_trees_left_out"] = masking.DataTreesLeftOut
	}
	if job, ok := s.drSvc.jobs.get(jobID); ok && job.startedBy != nil {
		return s.auditDRBackup(ctx, *job.startedBy, "dr.backup.created", meta)
	}
	return s.st.Mutate(ctx, model.SystemTenantID, func(sc store.Scope) error {
		event, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: actor, ActorKind: "system", Action: "dr.backup.created",
			TargetKind: model.Kind("core.dr_backup"), Meta: meta,
		})
		if err == nil && event.Seq == 0 {
			return store.ErrAuditSpoolFull
		}
		return err
	})
}

// auditDRBackup appends one system-ledger entry for a console act on a backup. The
// metadata names bundles and accounts, never a passphrase or a key.
func (s *Server) auditDRBackup(ctx context.Context, p auth.Principal, action string, meta map[string]any) error {
	return s.auditDR(ctx, p, action, model.Kind("core.dr_backup"), meta)
}

// auditDRRestore appends one system-ledger entry for a console act on a restore:
// uploads, request and job ids and accounts, never a passphrase, key or DSN reference.
func (s *Server) auditDRRestore(ctx context.Context, p auth.Principal, action string, meta map[string]any) error {
	return s.auditDR(ctx, p, action, model.Kind("core.dr_restore"), meta)
}

func (s *Server) auditDR(ctx context.Context, p auth.Principal, action string, kind model.Kind, meta map[string]any) error {
	return s.st.Mutate(ctx, model.SystemTenantID, func(sc store.Scope) error {
		event, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: p.Actor(), ActorKind: p.ActorKind(), Action: action,
			TargetKind: kind, Meta: meta,
		})
		if err != nil {
			return err
		}
		if event.Seq == 0 {
			return store.ErrAuditSpoolFull
		}
		return nil
	})
}

// maxBundleUpload caps the restore upload at 10 GiB.
const maxBundleUpload = 10 << 30

func (s *Server) handleRestoreUpload(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if s.drSvc == nil {
		s.writeError(w, r, errDRUnavailable)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBundleUpload)

	// A fresh install has never made a backup, so the directory may not exist yet.
	if err := os.MkdirAll(s.drSvc.cfg.BackupDir, 0o700); err != nil {
		s.writeError(w, r, fmt.Errorf("backup dir: %w", err))
		return
	}
	tmpFile, err := os.CreateTemp(s.drSvc.cfg.BackupDir, "restore-upload-*.drbundle")
	if err != nil {
		s.writeError(w, r, fmt.Errorf("create temp: %w", err))
		return
	}
	tmpPath := tmpFile.Name()

	written, err := io.Copy(tmpFile, r.Body)
	if err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		s.badRequest(w, r, s.refusalText(r, err, "upload failed"))
		return
	}
	_ = tmpFile.Close()

	manifest := s.inspectBundle(tmpPath, true)
	if manifest == nil {
		_ = os.Remove(tmpPath)
		s.badRequest(w, r, "invalid or corrupt DR bundle")
		return
	}

	uploadID := filepath.Base(tmpPath)
	if err := s.auditDRRestore(r.Context(), mc.Principal, "dr.restore.uploaded", map[string]any{"upload_id": uploadID, "size_bytes": written}); err != nil {
		_ = os.Remove(tmpPath)
		s.writeError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, restoreUploadResponse{
		UploadID: uploadID,
		Manifest: manifest,
		Filename: uploadID,
	})
}

// handleRestoreApply asks for a restore, which replaces the live data, so it asks
// for the deployment's administrative step-up as deleting and downloading a backup
// do (an API token never meets it). With the dual-control gate holding, the request
// waits for a distinct account's approval (handleRestoreApprove).
func (s *Server) handleRestoreApply(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	if s.drSvc == nil {
		s.writeError(w, r, errDRUnavailable)
		return
	}

	uploadID := chi.URLParam(r, "id")
	if uploadID == "" || strings.Contains(uploadID, "/") || strings.Contains(uploadID, "..") {
		s.badRequest(w, r, "invalid upload id")
		return
	}
	if !s.requireStepUp(w, r, p) {
		return
	}

	var req restoreApplyRequest
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid request body"))
		return
	}

	if s.drSvc.cfg.EngineKind == "postgres" {
		if req.Postgres == nil {
			s.badRequest(w, r, "PostgreSQL restore requires a separate empty db init target; use olivares dr restore for an occupied target")
			return
		}
		for name, value := range map[string]string{"dsn_ref": req.Postgres.DSNRef, "admin_dsn_ref": req.Postgres.AdminDSNRef, "scratch_dsn_ref": req.Postgres.ScratchDSNRef, "owner_dsn_ref": req.Postgres.OwnerDSNRef} {
			if name == "owner_dsn_ref" && value == "" {
				continue
			}
			if (!strings.HasPrefix(value, "file:") || len(value) <= 5) && (!strings.HasPrefix(value, "env:") || len(value) <= 4) {
				s.badRequest(w, r, name+" requires a file: or env: reference")
				return
			}
		}
	} else if req.Postgres != nil {
		s.badRequest(w, r, "PostgreSQL targets require a PostgreSQL deployment")
		return
	}

	bundlePath := filepath.Join(s.drSvc.cfg.BackupDir, uploadID)
	if _, err := os.Stat(bundlePath); os.IsNotExist(err) {
		s.badRequest(w, r, "upload not found — re-upload the bundle")
		return
	}

	// A gated restore records an intent; its distinct approver supplies the passphrase.
	// Compare the account before consulting its gate. Delegated credentials cannot
	// pass authzSystem; if that changes, the comparison must use the acted-for account.
	initiator := auth.PersonRefOf(p)
	if req.Postgres != nil || s.drSvc.requireDualControlRestoreFor(initiator.User, s.clock.Now().Time().UTC()) {
		if !initiator.Stable() {
			s.forbidden(w, r, errNoStableIdentity.Error())
			return
		}
		pr := s.drSvc.registerPending(uploadID, initiator, time.Now().UTC().Format(time.RFC3339), req.Postgres)
		if err := s.auditDRRestore(r.Context(), p, "dr.restore.requested", map[string]any{"upload_id": uploadID, "request_id": pr.RequestID}); err != nil {
			s.drSvc.dropPending(pr.RequestID)
			s.writeError(w, r, err)
			return
		}
		s.log.Info("dr: restore requested — awaiting a second approver (dual-control)",
			"request", pr.RequestID, "initiator", pr.Initiator, "initiator_user", pr.InitiatorUser, "upload", uploadID)
		writeJSON(w, http.StatusAccepted, restoreApplyResponse{AwaitingApproval: true, RequestID: pr.RequestID, Initiator: pr.Initiator})
		return
	}

	if req.Passphrase == "" {
		s.badRequest(w, r, "passphrase is required to decrypt backup keys")
		return
	}
	job := s.drSvc.jobs.create(drJobRestore, "restore "+uploadID)
	if err := s.auditDRRestore(r.Context(), p, "dr.restore.started", map[string]any{"upload_id": uploadID, "job": job.ID}); err != nil {
		s.failUnrecordedRestore(job.ID)
		s.writeError(w, r, err)
		return
	}
	s.rememberRestoreReceipt(job.ID, r, p.Actor())
	// The detached job must survive cancellation when the 202 response completes.
	go s.runRestore(context.WithoutCancel(r.Context()), job.ID, bundlePath, req.Passphrase, p.Actor())
	writeJSON(w, http.StatusAccepted, restoreApplyResponse{JobID: job.ID})
}

// handleRestoreApprove requires a distinct stable administrator account and
// its passphrase, and the deployment's administrative step-up: the approval is
// what starts the restore. Another credential of the requester cannot
// self-approve. CLI restore is outside this console gate.
func (s *Server) handleRestoreApprove(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	if s.drSvc == nil {
		s.writeError(w, r, errDRUnavailable)
		return
	}

	uploadID := chi.URLParam(r, "id")
	if uploadID == "" || strings.Contains(uploadID, "/") || strings.Contains(uploadID, "..") {
		s.badRequest(w, r, "invalid upload id")
		return
	}
	if !s.requireStepUp(w, r, p) {
		return
	}
	var req restoreApproveRequest
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid request body"))
		return
	}
	if req.RequestID == "" {
		s.badRequest(w, r, "request_id is required")
		return
	}
	if req.Passphrase == "" {
		s.badRequest(w, r, "passphrase is required to decrypt backup keys")
		return
	}

	approver := auth.PersonRefOf(p)
	pr, err := s.drSvc.approvePending(req.RequestID, uploadID, approver)
	if errors.Is(err, errSelfApprove) || errors.Is(err, errNoStableIdentity) {
		s.forbidden(w, r, s.sentinelText(r, err, errSelfApprove, errNoStableIdentity))
		return
	}
	if err != nil {
		s.badRequest(w, r, s.sentinelText(r, err, errNoPendingRestore))
		return
	}

	bundlePath := filepath.Join(s.drSvc.cfg.BackupDir, uploadID)
	if _, err := os.Stat(bundlePath); os.IsNotExist(err) {
		s.badRequest(w, r, "upload not found — re-upload the bundle")
		return
	}
	job := s.drSvc.jobs.create(drJobRestore, "restore "+uploadID+" (dual-control: "+pr.Initiator+"→"+p.Actor()+")")
	if err := s.auditDRRestore(r.Context(), p, "dr.restore.approved", map[string]any{
		"upload_id": uploadID, "request_id": pr.RequestID, "job": job.ID, "requested_by": pr.Initiator,
	}); err != nil {
		// The request stays pending, so the approval can be given again.
		s.drSvc.keepPending(pr)
		s.failUnrecordedRestore(job.ID)
		s.writeError(w, r, err)
		return
	}
	s.rememberRestoreReceipt(job.ID, r, p.Actor())
	// Record the accounts alongside their credential actors.
	s.log.Info("dr: restore approved under dual-control", "job", job.ID,
		"initiator", pr.Initiator, "initiator_user", pr.InitiatorUser,
		"approver", approver.Actor, "approver_user", approver.User)
	// The detached job must survive cancellation when the 202 response completes.
	go s.runApprovedRestore(context.WithoutCancel(r.Context()), job.ID, bundlePath, req.Passphrase, pr.Initiator+"+"+p.Actor(), pr.Postgres)
	writeJSON(w, http.StatusAccepted, restoreApplyResponse{JobID: job.ID})
}

// failUnrecordedRestore ends a restore job that never started because its ledger
// entry could not be written.
func (s *Server) failUnrecordedRestore(jobID string) {
	s.drSvc.jobs.update(jobID, func(j *drJob) {
		j.Status = drJobFailed
		j.Error = "the ledger entry for this restore could not be written; nothing was restored"
		j.DoneAt = time.Now().UTC().Format(time.RFC3339)
	})
}

func (s *Server) runRestore(ctx context.Context, jobID, bundlePath, passphrase, actor string) {
	svc := s.drSvc
	update := func(phase string, progress int) {
		svc.jobs.update(jobID, func(j *drJob) {
			j.Status = drJobRunning
			j.Phase = phase
			j.Progress = progress
		})
	}

	promoted := false
	fail := func(err error) {
		svc.jobs.update(jobID, func(j *drJob) {
			j.restartSafe = !promoted
			j.Status = drJobFailed
			j.Error = err.Error()
			j.DoneAt = time.Now().UTC().Format(time.RFC3339)
		})
		s.log.Error("dr: restore failed", "job", jobID, "err", err)
	}

	// This runner promotes SQLite in place. PostgreSQL approvals use the separate-target
	// callback and never stage anything in the serving data directory here.
	if svc.cfg.EngineKind != "sqlite" {
		fail(fmt.Errorf("engine %q not supported for web restore (use CLI for postgres)", svc.cfg.EngineKind))
		return
	}

	// Hold the exclusive restore guard from the first read through key/store
	// replacement. Refuse concurrent boot or restore rather than queueing it.
	guard, gerr := acquireConsoleRestoreGuard(svc.cfg)
	if gerr != nil {
		fail(gerr)
		return
	}
	defer guard.release()
	// A request authorized before maintenance may start after the first job
	// released its guard. Keep that job's custody and recovery advice intact.
	if svc.restartRequired.Load() {
		fail(fmt.Errorf("live store is stopped for an earlier restore; follow that job's recovery or restart instruction before applying another bundle"))
		return
	}

	update("extracting", 10)

	// The working folder holds the bundle unpacked and a copy of its store to verify: on disk,
	// in the backup directory (or the engine's TMPDIR), never in a /tmp held in memory. No room
	// there refuses the restore before anything was written.
	need, err := consoleRestoreNeed(bundlePath)
	if err != nil {
		fail(err)
		return
	}
	scratchDir := restoreScratchDir(bundlePath)
	scr, err := dr.MakeEngineScratch(drRestoreScratchPrefix, need, scratchDir)
	if err != nil {
		fail(err)
		return
	}
	defer scr.Remove()
	tmpDir := scr.Dir

	f, err := os.Open(bundlePath)
	if err != nil {
		fail(err)
		return
	}
	manifest, kdfParams, err := dr.ExtractBundle(f, tmpDir)
	_ = f.Close()
	if err != nil {
		fail(fmt.Errorf("extract bundle: %w", err))
		return
	}
	if err := dr.CheckImportCompatibility(manifest, s.version); err != nil {
		fail(err)
		return
	}

	// No digest is taken of the snapshot here: the manifest is untrusted until
	// VerifyBundleIntegrity authenticates it below, and that call also digests the
	// snapshot member and opens it when sealed.

	update("decrypting_keys", 30)

	cipher, err := dr.OpenCipher([]byte(passphrase), kdfParams)
	if err != nil {
		fail(fmt.Errorf("open cipher (wrong passphrase?): %w", err))
		return
	}
	if err := dr.VerifyBundleIntegrity(tmpDir, manifest, kdfParams, cipher, false); err != nil {
		fail(fmt.Errorf("verify bundle authentication: %w", err))
		return
	}

	update("verifying_bundle", 40)

	if svc.cfg.CheckAuditKey != nil {
		if err := svc.cfg.CheckAuditKey(manifest); err != nil {
			fail(err)
			return
		}
	}
	// Verify ledger continuity in scratch before overwriting live keys or data.
	if rep, verr := verifyBundleScratch(ctx, tmpDir, manifest, cipher, s.signer, svc.cfg.RegisterSchema); verr != nil {
		fail(fmt.Errorf("pre-restore verification: %w", verr))
		return
	} else if !rep.OK {
		fail(fmt.Errorf("bundle is NOT ledger-continuity-safe; live store left untouched: %s", strings.Join(rep.Problems, "; ")))
		return
	}

	dataDir := svc.cfg.DataDir
	// Where the bundle's files go, decided while nothing is changed yet. A console
	// restore replaces the estate in place: the live sign-in trees are moved aside,
	// and a registered folder is written over by files of the same name.
	treeTargets, err := dr.PlanTreeRestore(manifest, dataDir, "", true, true)
	if err != nil {
		fail(fmt.Errorf("place the files of the bundle: %w", err))
		return
	}
	// A file the restore replaces in a registered folder is kept beside it until the
	// restore completes, so a restore that stops part way can give the folder back.
	suffix := ".pre-restore-" + jobID
	for i := range treeTargets {
		treeTargets[i].Keep = suffix
	}
	if err := checkConsoleRestoreWrites(dataDir, manifest, treeTargets); err != nil {
		fail(err)
		return
	}
	// What the bundle holds for each registered folder: the restore's journal names it.
	treeEntries := make([][]dr.TreeEntry, len(treeTargets))
	for i, tg := range treeTargets {
		if tg.Tree.Kind == dr.TreeKindData {
			continue
		}
		if treeEntries[i], err = dr.ListTree(cipher, tmpDir, tg.Tree); err != nil {
			fail(err)
			return
		}
	}
	stage, err := stageConsoleRestoreKeys(dataDir, tmpDir, manifest, cipher)
	if err != nil {
		fail(err)
		return
	}
	defer func() {
		if err := os.RemoveAll(stage.dir); err != nil {
			s.log.Error("dr: private restore staging cleanup failed", "path", stage.dir, "err", err)
		}
	}()
	same := dr.SameInstallation(dataDir, manifest)

	if svc.cfg.QuiesceStore == nil {
		fail(fmt.Errorf("live store cannot drain safely for console restore; use CLI restore with the engine stopped"))
		return
	}
	svc.beginMaintenance(jobID)
	update("draining_store", 45)
	drainCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = svc.cfg.QuiesceStore(drainCtx)
	cancel()
	if err != nil {
		fail(fmt.Errorf("drain store: %w; live data and keys were not replaced; restart the engine before retrying", err))
		return
	}
	if err := stage.preserve(ctx, dataDir, suffix); err != nil {
		fail(fmt.Errorf("preserve current state: %w; live data and keys were not replaced; restart the engine before retrying", err))
		return
	}
	preservation := fmt.Sprintf("previous state preserved as *%s in %s (remove once satisfied)", suffix, dataDir)
	svc.jobs.update(jobID, func(j *drJob) { j.Notes = preservation })
	svc.atRestoreBoundary("preserved")
	// From here until the journal is removed, a stop leaves the journal behind and
	// the next start puts the preserved state back (RecoverInterruptedConsoleRestore):
	// the store, the keys and the data folders are never served from two estates.
	journal, err := writeConsoleRestoreJournal(dataDir, jobID, suffix, stage, treeTargets, treeEntries)
	if err != nil {
		fail(fmt.Errorf("record the restore journal: %w; live data and keys were not replaced; restart the engine before retrying", err))
		return
	}
	svc.atRestoreBoundary("journaled")
	// A restore that cannot finish changes nothing: from here a failure puts the state
	// before it back at once, from the copies it preserved, and removes what it wrote
	// (rollbackConsoleRestore, which needs no room). Should that fail too, the journal
	// stays and the next start finishes it.
	var files dr.TreeRestoreReport
	undo := func(cause error) {
		left := dr.UndoTreeRestore(files, suffix)
		if err := rollbackConsoleRestore(dataDir, journal, nil); err != nil {
			fail(fmt.Errorf("%w; putting back the state before this restore failed too (%w); restart the engine: it puts back the state before this restore (*%s) before it serves", cause, err, suffix))
			return
		}
		promoted = false
		svc.jobs.update(jobID, func(j *drJob) { j.Notes = "" })
		err := fmt.Errorf("nothing was restored: %w; the state before this restore is back (the copies it kept as *%s are back under their names, and what it wrote is removed); restart the engine to serve again", cause, suffix)
		if left != nil {
			err = fmt.Errorf("%w; left as it is: %w", err, left)
		}
		fail(err)
	}
	// The restart that loads this estate applies the erasures its backup predates
	// before it serves (dr.ErasureReplayMarker).
	if err := dr.MarkErasureReplay(dataDir); err != nil {
		undo(fmt.Errorf("mark the erasure replay: %w", err))
		return
	}
	if err := dr.MarkRestoredSessions(dataDir); err != nil {
		undo(fmt.Errorf("mark the restored sessions: %w", err))
		return
	}
	svc.atRestoreBoundary("erasure_marked")
	update("restoring_store", 50)
	snapshotPath := filepath.Join(tmpDir, filepath.FromSlash(manifest.Store.File))
	if err := promoteSQLiteSnapshot(ctx, snapshotPath, filepath.Join(dataDir, "olivares.db")); err != nil {
		undo(fmt.Errorf("restore store: %w", err))
		return
	}
	promoted = true
	svc.atRestoreBoundary("store_promoted")
	count, err := stage.promoteKeys(dataDir)
	if err != nil {
		if rollbackErr := stage.rollback(dataDir, count); rollbackErr != nil {
			fail(fmt.Errorf("%w; rollback failed: %w; do not restart until the database and all custody keys are recovered from the preserved state or the complete bundle", err, rollbackErr))
		} else {
			promoted = false
			if err := removeConsoleRestoreJournal(dataDir); err != nil {
				s.log.Warn("dr: the journal of a restore that changed nothing could not be removed; the next start puts the preserved state back", "job", jobID, "err", err)
			}
			fail(fmt.Errorf("%w; rolled back to the pre-restore state; restart the engine before retrying", err))
		}
		return
	}
	svc.atRestoreBoundary("keys_promoted")
	filesNote := ""
	if len(treeTargets) > 0 {
		update("restoring_files", 80)
		if err := dr.PreserveDataTrees(treeTargets, suffix); err != nil {
			undo(err)
			return
		}
		rep, err := dr.RestoreTreesWith(cipher, tmpDir, treeTargets, svc.cfg.RestoreTree)
		files = rep
		if err != nil {
			undo(fmt.Errorf("the files are not restored: %w", err))
			return
		}
		filesNote = fmt.Sprintf(". Restored %d files (%d bytes) from %d folders", rep.Files, rep.Bytes, len(treeTargets))
		for _, m := range rep.ParentsMade {
			how := fmt.Sprintf("default mode %#o applied: the bundle has no record of it", m.Mode)
			switch {
			case m.AsRecorded && m.OwnerGiven:
				how = fmt.Sprintf("mode %#o and owner as the backup found it", m.Mode)
			case m.AsRecorded:
				how = fmt.Sprintf("mode %#o as the backup found it; its owner is the engine's account", m.Mode)
			case m.Elsewhere:
				how = fmt.Sprintf("default mode %#o applied: the folder goes elsewhere than where the backup was taken", m.Mode)
			}
			filesNote += fmt.Sprintf("; made %s (%s)", m.Path, how)
		}
		for _, s := range rep.ParentsSkipped {
			filesNote += "; left as made: " + s
		}
		for _, link := range rep.LinksLeft {
			filesNote += "; " + dr.LinkLeftNote(link)
		}
	}
	svc.atRestoreBoundary("files_restored")
	// The commit point: from here a start keeps the restored estate.
	if err := removeConsoleRestoreJournal(dataDir); err != nil {
		fail(fmt.Errorf("the restore is in place but its journal %s could not be removed (%w); the next start puts back the state before it", consoleRestoreJournalPath(dataDir), err))
		return
	}
	svc.atRestoreBoundary("committed")
	if err := dr.CommitTreeRestore(files, suffix); err != nil {
		s.log.Warn("dr: a restored folder keeps copies of the files the restore replaced", "job", jobID, "err", err)
		filesNote += fmt.Sprintf("; these copies of the files it replaced could not be removed: %v", err)
	}
	getenv := svc.cfg.Getenv
	if getenv == nil {
		getenv = envconfig.Get
	}
	custody := dr.RestoreCustodyNote("restore verified and promoted in place", manifest, dataDir, same, getenv)

	update("promoted", 90)

	// The closed store cannot sign any restored event until restart reloads custody.
	s.log.Warn("dr: restore verified in scratch and promoted — restart the engine to load the restored keys and module state",
		"job", jobID, "actor", actor, "engine", manifest.EngineKind)

	notes := custody + ". " + preservation + filesNote
	// The license, last: what this server gets of the bundle's, and whether it has one to start with.
	if svc.cfg.RestoreLicense != nil {
		if line := svc.cfg.RestoreLicense(tmpDir, manifest, cipher); line != "" {
			notes += ". " + line
		}
	}
	if svc.cfg.NotCarried != nil {
		for _, line := range svc.cfg.NotCarried(manifest) {
			s.log.Warn("dr: restored from a bundle that does not hold everything", "job", jobID, "missing", line)
			notes += ". Warning: " + line
		}
	}
	if w := manifest.UnsealedSnapshotWarning(); w != "" {
		s.log.Warn("dr: restored from a bundle whose store snapshot is not encrypted", "job", jobID)
		notes += ". Warning: " + w
	}
	svc.jobs.update(jobID, func(j *drJob) {
		j.Status = drJobCompleted
		j.Phase = "restart_required"
		j.Notes = notes
		j.Progress = 100
		j.DoneAt = time.Now().UTC().Format(time.RFC3339)
	})
}

// beginMaintenance pins the job whose recovery advice applies until restart.
func (ds *drService) beginMaintenance(jobID string) {
	ds.smu.Lock()
	ds.maintenanceJob = jobID
	ds.smu.Unlock()
	ds.restartRequired.Store(true)
}

// rememberRestoreReceipt grants only this job's progress to the credential that
// already passed system:admin and the restore policy. The grant expires in ten
// minutes or at restart; it cannot authorize another request or any store write.
func (s *Server) rememberRestoreReceipt(jobID string, r *http.Request, actor string) {
	token, _, err := s.requestCredential(r)
	if err != nil || token == "" {
		return
	}
	hash := sha256.Sum256([]byte(token))
	s.drSvc.jobs.update(jobID, func(j *drJob) {
		j.receiptHash = hash
		j.receiptUntil = time.Now().Add(10 * time.Minute)
		j.receiptActor = actor
	})
}

// restoreMaintenance answers before authentication touches the closed store.
// The restore administrator can reconnect to its read-only job receipt; all
// other requests remain unavailable until custody and module state reload.
func (s *Server) restoreMaintenance(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		svc := s.drSvc
		if svc == nil || !svc.restartRequired.Load() {
			next.ServeHTTP(w, r)
			return
		}
		// Liveness must not restart a pod during promotion or key recovery.
		// These existing handlers never touch the stopped store; readiness does.
		if r.Method == http.MethodGet {
			switch r.URL.Path {
			case "/livez":
				s.handleLivez(w, r, ModuleContext{})
				return
			case "/healthz":
				s.handleHealth(w, r, ModuleContext{})
				return
			}
		}
		svc.smu.Lock()
		jobID := svc.maintenanceJob
		svc.smu.Unlock()
		job, ok := svc.jobs.get(jobID)
		token, cookieAuth, err := s.requestCredential(r)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		if cookieAuth && !validBrowserCSRF(r, token) {
			s.writeError(w, r, s.originRefusal(r))
			return
		}
		hash := sha256.Sum256([]byte(token))
		receipt := ok && token != "" && time.Now().Before(job.receiptUntil) && subtle.ConstantTimeCompare(hash[:], job.receiptHash[:]) == 1
		if receipt && r.Method == http.MethodGet {
			w.Header().Set("Cache-Control", "no-store")
			if h := actorHolderFrom(r.Context()); h != nil {
				h.actor = job.receiptActor
			}
			switch r.URL.Path {
			case "/v1/console/dr/jobs":
				writeJSON(w, http.StatusOK, map[string]any{"items": []drJob{job}})
				return
			case "/v1/console/dr/jobs/" + jobID + "/stream":
				s.streamDRJob(w, r, jobID)
				return
			}
		}
		var body errorBody
		body.Error.Code = "restore_restart_required"
		switch {
		case !ok || job.Status == drJobPending || job.Status == drJobRunning:
			body.Error.Message = "Restore is still running with the live store stopped. Wait for its result before restarting."
		case job.Status == drJobFailed && !job.restartSafe:
			body.Error.Message = "Restore requires complete custody recovery. Do not restart until all custody keys from the bundle are restored, including keys not yet attempted; consult the restore job or DR runbook."
		default:
			body.Error.Message = "The live store is stopped. Restart the engine to load the signing keys and module state before continuing."
		}
		w.Header().Set("Retry-After", "30")
		writeJSON(w, http.StatusServiceUnavailable, body)
	})
}

// validRestoredKeyName accepts only a plain file name. The key files are written into the
// data dir after the store is restored, and a name from the bundle's manifest must not pick
// another directory or the store's own files; it is checked before anything changes.
func validRestoredKeyName(name string) error {
	if name == "" || name == "." || name == ".." || name == ".gitignore" || name != filepath.Base(name) || strings.HasPrefix(name, "olivares.db") {
		return fmt.Errorf("bundle key name %q is not a plain file name", name)
	}
	return nil
}

// promoteSQLiteSnapshot restores through SQLite's backup API. SQLite owns the
// destination write transaction and WAL, so active connections cannot replay old
// pages over the snapshot, and a failed copy rolls back without unlinking live files.
func promoteSQLiteSnapshot(ctx context.Context, snapshot, dbPath string) error {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	// The engine pool is drained; an external SQLite writer can still hold a transaction.
	if _, err := conn.ExecContext(ctx, "PRAGMA busy_timeout = 5000"); err != nil {
		return fmt.Errorf("restore busy_timeout: %w", err)
	}
	return conn.Raw(func(raw any) error {
		restorer, ok := raw.(interface {
			NewRestore(string) (*sqlite.Backup, error)
		})
		if !ok {
			return fmt.Errorf("SQLite driver does not support snapshot restore")
		}
		backup, err := restorer.NewRestore(snapshot)
		if err != nil {
			return err
		}
		for more := true; more; {
			if err = ctx.Err(); err != nil {
				break
			}
			more, err = backup.Step(128)
			if err != nil {
				break
			}
		}
		return errors.Join(err, backup.Finish())
	})
}

func (s *Server) handleDRJobStream(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if s.drSvc == nil {
		s.writeError(w, r, errDRUnavailable)
		return
	}

	jobID := chi.URLParam(r, "id")
	if jobID == "" {
		s.badRequest(w, r, "job id required")
		return
	}

	s.streamDRJob(w, r, jobID)
}

func (s *Server) streamDRJob(w http.ResponseWriter, r *http.Request, jobID string) {
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, cancel := s.drSvc.jobs.broker.subscribe(jobID)
	defer cancel()

	if writeFrame(rc, w, ": connected\n\n") != nil {
		return
	}

	if current, ok := s.drSvc.jobs.get(jobID); ok {
		payload, _ := json.Marshal(current)
		if writeFrame(rc, w, fmt.Sprintf("event: job\ndata: %s\n\n", payload)) != nil {
			return
		}
		if drJobDone(current.Status) {
			return
		}
	}

	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case job, ok := <-ch:
			if !ok {
				return
			}
			payload, err := json.Marshal(job)
			if err != nil {
				continue
			}
			if writeFrame(rc, w, fmt.Sprintf("event: job\ndata: %s\n\n", payload)) != nil {
				return
			}
			if drJobDone(job.Status) {
				return
			}
		case <-ticker.C:
			if writeFrame(rc, w, ": ping\n\n") != nil {
				return
			}
		}
	}
}

func (s *Server) handleGetDRSchedule(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if s.drSvc == nil {
		s.writeError(w, r, errDRUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, s.drScheduleView())
}

func (s *Server) handlePutDRSchedule(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	if s.drSvc == nil {
		s.writeError(w, r, errDRUnavailable)
		return
	}

	var req drScheduleRequest
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid request body"))
		return
	}
	req.Cron = strings.TrimSpace(req.Cron)
	if req.Retain < 0 {
		s.badRequest(w, r, "retain_days must be >= 0")
		return
	}
	// Use the runner's grammar when validating a schedule.
	if req.Cron != "" {
		if _, err := cron.Parse(req.Cron); err != nil {
			s.badRequest(w, r, "invalid cron: "+s.refusalText(r, err, "the expression is not a 5-field cron expression"))
			return
		}
	}
	if req.Enabled && req.Cron == "" {
		s.badRequest(w, r, "an enabled schedule needs a cron expression")
		return
	}
	if err := validateDRProtection(req); err != nil {
		s.badRequest(w, r, s.refusalText(r, err, "invalid protection settings"))
		return
	}
	if err := validateDROffsiteRegion(req.Offsite); err != nil {
		s.badRequest(w, r, s.refusalText(r, err, "with no endpoint, the offsite region takes letters, digits and hyphens only"))
		return
	}

	if req.LocalTarget != nil {
		if !p.Superadmin {
			s.forbidden(w, r, "A system administrator is required to select a backup disk.")
			return
		}
		if *req.LocalTarget != "" {
			pin, err := pinDRBackupDirectory(*req.LocalTarget, true)
			if err != nil {
				s.badRequest(w, r, "The selected backup disk must be mounted and writable.")
				return
			}
			_ = pin.Close()
		}
	}
	// Persist the schedule and restore policy before publishing in-memory state.
	s.drSvc.scheduleOpMu.Lock()
	defer s.drSvc.scheduleOpMu.Unlock()
	now := s.clock.Now().Time().UTC()
	next := s.drSvc.scheduleSnapshot()
	cur := next
	// Turning retention on or shortening it lets the next scheduled run remove
	// bundles, so it asks for the step-up a delete asks for (no token meets it) and
	// is recorded with the schedule. A PUT that keeps retain_days is untouched.
	var retention *model.AuditDraft
	shortened := req.Retain > 0 && (next.Retain == 0 || req.Retain < next.Retain)
	// So do an offsite GFS shortening, the other way to the same prune, every
	// registration or change of local_target, retention on or off, and every
	// registration, change or removal of the offsite target (its endpoint, region, prefix,
	// bucket or credential), whatever its GFS counts: each target is where the product's
	// data goes, and the run prunes whatever directory it names (offsite, the prefix). They are recorded in the
	// schedule's one entry below, with the old and new target.
	moved := req.LocalTarget != nil && *req.LocalTarget != cur.LocalTarget
	offsiteMoved := req.Offsite != nil && offsiteTargetOf(req.Offsite) != offsiteTargetOf(cur.Offsite)
	if shortened || moved || offsiteMoved || offsiteGFSShortened(cur.Offsite, req.Offsite) {
		if !s.requireStepUp(w, r, p) {
			return
		}
	}
	if shortened {
		retention = &model.AuditDraft{
			Actor: p.Actor(), ActorKind: p.ActorKind(), Action: "dr.schedule.retention_shortened",
			TargetKind: model.Kind("core.dr_schedule"),
			Meta:       map[string]any{"retain_days_from": next.Retain, "retain_days_to": req.Retain},
		}
	}
	next.Enabled = req.Enabled
	next.Cron = req.Cron
	next.Retain = req.Retain
	if req.LocalTarget != nil {
		next.LocalTarget = *req.LocalTarget
	}
	if req.VerifyCron != nil {
		next.VerifyCron = strings.TrimSpace(*req.VerifyCron)
	}
	if req.RPOHours != nil {
		next.RPOHours = *req.RPOHours
	}
	if req.RTOMinutes != nil {
		next.RTOMinutes = *req.RTOMinutes
	}
	if req.Offsite != nil {
		next.setOffsite(req.Offsite)
	}
	dualControlChange := applyDualControlRequest(&next, req.RequireDualControl, now, auth.PersonRefOf(p).User)
	// Every change is recorded with the schedule, in one entry: the retention entry
	// when retention turned on or shortened, dr.schedule.changed otherwise.
	if changes := drScheduleChanges(cur, next, dualControlChange); len(changes) > 0 {
		if retention == nil {
			retention = &model.AuditDraft{
				Actor: p.Actor(), ActorKind: p.ActorKind(), Action: "dr.schedule.changed",
				TargetKind: model.Kind("core.dr_schedule"), Meta: map[string]any{},
			}
		}
		for k, v := range changes {
			retention.Meta[k] = v
		}
	}
	if err := s.persistDRSchedule(r.Context(), next, "", retention); err != nil {
		s.writeError(w, r, fmt.Errorf("persist DR schedule: %w", err))
		return
	}
	s.drSvc.setSchedule(func(d *drSchedule) { *d = next })

	s.log.Info("dr: schedule updated", "enabled", req.Enabled, "cron", req.Cron,
		"retain_days", req.Retain, "require_dual_control_restore", next.dualControlArmed(now),
		"dual_control_change", dualControlChange, "dual_control_disarm_effective_at", next.DisarmAt,
		"dual_control_disarm_requested_by", next.DisarmBy, "actor", p.Actor())
	writeJSON(w, http.StatusOK, s.drScheduleView())
}

// applyDualControlRequest preserves an omitted gate, arms immediately and
// records delayed disarms. Re-arming cancels a disarm and clears its requester.
// Repeated disarms keep their instant and requester; collapsing a spent instant
// keeps DisarmBy so the disarmer cannot restore by asking again.
func applyDualControlRequest(next *drSchedule, want *bool, now time.Time, account string) string {
	switch {
	case want == nil:
		return "unchanged"
	case *want:
		if next.RequireDualControl && next.DisarmAt == "" && next.DisarmBy == "" {
			return "unchanged"
		}
		canceled := next.disarmPending(now)
		next.RequireDualControl = true
		next.DisarmAt = ""
		next.DisarmBy = ""
		if canceled {
			return "disarm_cancelled" //nolint:misspell // wire value, kept for compatibility
		}
		return "armed"
	case !next.dualControlArmed(now):
		// Not armed (never was, or a previous disarm already took effect): collapse
		// to the plain off state so the stored config stops carrying a spent instant.
		// DisarmBy stays: it records who freed this estate, and the gate still holds
		// against them until someone re-arms.
		next.RequireDualControl = false
		next.DisarmAt = ""
		return "unchanged"
	case next.disarmPending(now):
		return "disarm_pending" // already scheduled — do not move it, nor whose it is
	default:
		next.DisarmAt = now.Add(drDualControlDisarmDelay).Format(time.RFC3339)
		next.DisarmBy = account
		return "disarm_scheduled"
	}
}

// drScheduleChanges names what a schedule PUT changed, as <field>_from and
// <field>_to pairs, and dual_control when the restore gate moved. The offsite
// settings are summarized without their credential reference; a changed offsite
// target adds its old and new endpoint, region, prefix and bucket, and only whether
// the credential reference changed.
func drScheduleChanges(cur, next drSchedule, dualControl string) map[string]any {
	out := map[string]any{}
	diff := func(field string, from, to any) {
		if from != to {
			out[field+"_from"], out[field+"_to"] = from, to
		}
	}
	diff("enabled", cur.Enabled, next.Enabled)
	diff("cron", cur.Cron, next.Cron)
	diff("retain_days", cur.Retain, next.Retain)
	diff("local_target", cur.LocalTarget, next.LocalTarget)
	diff("verify_cron", cur.VerifyCron, next.VerifyCron)
	diff("rpo_hours", cur.RPOHours, next.RPOHours)
	diff("rto_minutes", cur.RTOMinutes, next.RTOMinutes)
	diff("offsite", drOffsiteSummary(cur.Offsite), drOffsiteSummary(next.Offsite))
	if from, to := offsiteTargetOf(cur.Offsite), offsiteTargetOf(next.Offsite); from != to {
		out["offsite_endpoint_from"], out["offsite_endpoint_to"] = from.endpoint, to.endpoint
		out["offsite_region_from"], out["offsite_region_to"] = from.region, to.region
		out["offsite_prefix_from"], out["offsite_prefix_to"] = from.prefix, to.prefix
		out["offsite_bucket_from"], out["offsite_bucket_to"] = from.bucket, to.bucket
		out["offsite_credential_ref_changed"] = from.credentialRef != to.credentialRef
	}
	if dualControl != "unchanged" {
		out["dual_control"] = dualControl
	}
	return out
}

// drOffsiteTarget is where the scheduled copies go and what they go with: the
// endpoint, the region (the host when no endpoint is set), the prefix (the directory
// the run's GFS prune lists and deletes in), the bucket and the credential reference.
// No bucket is no target.
type drOffsiteTarget struct{ endpoint, region, prefix, bucket, credentialRef string }

func offsiteTargetOf(o *drOffsite) drOffsiteTarget {
	if o == nil || o.Bucket == "" {
		return drOffsiteTarget{}
	}
	return drOffsiteTarget{endpoint: o.Endpoint, region: o.Region, prefix: o.Prefix, bucket: o.Bucket, credentialRef: o.CredentialRef}
}

// offsiteGFSShortened reports whether a saved offsite policy keeps fewer copies than
// the current one. All counts zero keeps every copy, so a policy that prunes where
// none did (including a new offsite target) is a shortening, and one that keeps
// every copy is not. Otherwise any count below its current value is, a tier dropped
// to zero included. An omitted offsite, or one with no bucket, prunes nothing.
func offsiteGFSShortened(cur, next *drOffsite) bool {
	if next == nil || next.Bucket == "" {
		return false
	}
	counts := func(o *drOffsite) [5]int {
		if o == nil {
			return [5]int{}
		}
		return [5]int{o.GFS.Daily, o.GFS.Weekly, o.GFS.Monthly, o.GFS.Yearly, o.GFS.KeepLast}
	}
	was, now := counts(cur), counts(next)
	if now == ([5]int{}) {
		return false
	}
	if was == ([5]int{}) {
		return true
	}
	for i := range was {
		if now[i] < was[i] {
			return true
		}
	}
	return false
}

// drOffsiteSummary is the offsite target and its GFS counts, without the
// credential reference.
func drOffsiteSummary(o *drOffsite) string {
	if o == nil {
		return ""
	}
	return fmt.Sprintf("endpoint=%s region=%s bucket=%s prefix=%s gfs=daily:%d,weekly:%d,monthly:%d,yearly:%d,keep_last:%d",
		o.Endpoint, o.Region, o.Bucket, o.Prefix, o.GFS.Daily, o.GFS.Weekly, o.GFS.Monthly, o.GFS.Yearly, o.GFS.KeepLast)
}

// drScheduleView derives next_run and reports the effective restore gate.
// Pending disarms remain visible; spent instants are omitted from the response.
func (s *Server) drScheduleView() drSchedule {
	now := s.clock.Now().Time().UTC()
	sched := s.drSvc.scheduleSnapshot()
	sched.TargetFreeBytes = drTargetFreeBytes(s.drSvc.cfg.BackupDir)
	if sched.LocalTarget != "" {
		sched.TargetFreeBytes = nil
		if pin, err := pinDRBackupDirectory(sched.LocalTarget, true); err == nil {
			sched.TargetFreeBytes = drTargetFreeBytes(pin.Path)
			_ = pin.Close()
		}
	}
	// Status reads use the persisted scheduled restore point, never extracting
	// every retained database snapshot just to display an age.
	latest, parseErr := time.Parse(time.RFC3339, sched.LastBackup)
	if parseErr == nil {
		age := int64(now.Sub(latest) / time.Second)
		if age < 0 {
			age = 0
		}
		sched.BackupAgeSeconds = &age
		if sched.RPOHours > 0 {
			exceeded := age > int64(sched.RPOHours)*3600
			sched.RPOExceeded = &exceeded
		}
	}
	if sched.RTOMinutes > 0 && drVerifyRestored(sched) {
		exceeded := sched.rtoExceeded()
		sched.RTOExceeded = &exceeded
	}
	sched.NextRun = ""
	if sched.Enabled && sched.Cron != "" {
		if spec, err := cron.Parse(sched.Cron); err == nil {
			if next, ok := nextDRCronAfter(spec, s.clock.Now().Time()); ok {
				sched.NextRun = next.UTC().Format(time.RFC3339)
			}
		}
	}
	// Compute both answers before omitting a spent instant; clearing it first
	// would make the stored armed flag hold the gate indefinitely.
	armed, pending := sched.dualControlArmed(now), sched.disarmPending(now)
	if !pending {
		sched.DisarmAt = ""
	}
	sched.RequireDualControl = armed
	return sched
}

// handleListPendingRestores lists restore requests awaiting a second approver, so a
// distinct admin can find and approve one (dual-control).
func (s *Server) handleListPendingRestores(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if s.drSvc == nil {
		s.writeError(w, r, errDRUnavailable)
		return
	}
	s.drSvc.pmu.Lock()
	items := make([]pendingRestore, 0, len(s.drSvc.pending))
	for _, pr := range s.drSvc.pending {
		items = append(items, *pr)
	}
	s.drSvc.pmu.Unlock()
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt > items[j].CreatedAt })
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleListDRJobs(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if s.drSvc == nil {
		s.writeError(w, r, errDRUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.drSvc.jobs.list()})
}
