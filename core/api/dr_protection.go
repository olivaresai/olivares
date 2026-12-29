// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/cron"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

type drProtection struct {
	LocalTarget string `json:"local_target,omitempty"`
	VerifyCron  string `json:"verify_cron,omitempty"`
	RPOHours    int    `json:"rpo_hours,omitempty"`
	// RTOMinutes is the restore time the operator commits to. The scheduled
	// restore test measures against it; zero sets no target.
	RTOMinutes int        `json:"rto_minutes,omitempty"`
	Offsite    *drOffsite `json:"offsite,omitempty"`
}

type drVerificationResult struct {
	LastVerify              string `json:"last_verify,omitempty"`
	LastVerifyStatus        string `json:"last_verify_status,omitempty"`
	LastVerifyError         string `json:"last_verify_error,omitempty"`
	LastVerifyFailureReason string `json:"last_verify_failure_reason,omitempty"`
	// LastVerifyRTOMillis is how long the last restore test took (extract,
	// authenticate, decrypt, restore into scratch, re-verify the ledger).
	LastVerifyRTOMillis int64 `json:"last_verify_rto_ms,omitempty"`
	// LastVerifyBundle is the copy the last restore test checked: the newest
	// scheduled backup when the test began.
	LastVerifyBundle string `json:"last_verify_bundle,omitempty"`
	// LastVerifyUnknownContent are the paths of the data directory that the checked
	// bundle names as content no version of the server declares, which it does not
	// carry: its ledger restores, and the test ends failed with LastVerifyFailureReason
	// "unknown_content", matching `olivares dr verify` exit 7.
	LastVerifyUnknownContent []string `json:"last_verify_unknown_content,omitempty"`
}

// drVerifyRestored reports whether a restore test's ledger restored: completed, or
// failed solely because the bundle carried unknown_content.
func drVerifyRestored(d drSchedule) bool {
	return d.LastVerifyStatus == drJobCompleted ||
		(d.LastVerifyStatus == drJobFailed && d.LastVerifyFailureReason == drFailureUnknownContent)
}

type drOffsite struct {
	Endpoint      string `json:"endpoint,omitempty"`
	Bucket        string `json:"bucket"`
	Region        string `json:"region,omitempty"`
	Prefix        string `json:"prefix,omitempty"`
	CredentialRef string `json:"credential_ref"`
	GFS           drGFS  `json:"gfs"`
}

type drGFS struct {
	Daily    int `json:"daily"`
	Weekly   int `json:"weekly"`
	Monthly  int `json:"monthly"`
	Yearly   int `json:"yearly"`
	KeepLast int `json:"keep_last"`
}

func validateDRProtection(req drScheduleRequest) error {
	if req.LocalTarget != nil && !validDRLocalTarget(*req.LocalTarget) {
		return publicError("local_target must name a managed backup disk")
	}
	if req.VerifyCron != nil && strings.TrimSpace(*req.VerifyCron) != "" {
		if _, err := cron.Parse(strings.TrimSpace(*req.VerifyCron)); err != nil {
			// cron.Parse refuses with a cron.SyntaxError, which names only the caller's
			// expression; any other error is not public.
			var syntax cron.SyntaxError
			if errors.As(err, &syntax) {
				return publicError("invalid verify_cron: " + syntax.ClientMessage())
			}
			return fmt.Errorf("invalid verify_cron: %w", err)
		}
	}
	if req.RPOHours != nil && (*req.RPOHours < 1 || *req.RPOHours > 8760) {
		return publicError("rpo_hours must be between 1 and 8760")
	}
	if req.RTOMinutes != nil && (*req.RTOMinutes < 0 || *req.RTOMinutes > 10080) {
		return publicError("rto_minutes must be between 0 (no target) and 10080")
	}
	o := req.Offsite
	if o == nil || o.Bucket == "" {
		return nil
	}
	name, ok := strings.CutPrefix(o.CredentialRef, "store:")
	if !ok || auth.ValidateSecretName(name) != "" {
		return publicError("offsite credentials need a store:<name> reference")
	}
	if o.Endpoint != "" {
		u, err := url.Parse(o.Endpoint)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return publicError("offsite endpoint must be HTTPS without credentials, query or fragment")
		}
	}
	for _, n := range []int{o.GFS.Daily, o.GFS.Weekly, o.GFS.Monthly, o.GFS.Yearly, o.GFS.KeepLast} {
		if n < 0 || n > 3650 {
			return publicError("offsite GFS counts must be between 0 and 3650")
		}
	}
	return nil
}

// validateDROffsiteRegion guards a schedule PUT: with no endpoint the region is the
// host (https://s3.<region>.amazonaws.com), so it can never carry one, and AWS regions
// are letters, digits and hyphens. A custom endpoint names the host itself and its
// region only signs the requests, where S3-compatible servers take more (MinIO:
// "eu_central"). A schedule saved before this rule still loads and keeps copying.
func validateDROffsiteRegion(o *drOffsite) error {
	if o == nil || o.Bucket == "" || o.Endpoint != "" {
		return nil
	}
	if strings.TrimLeft(o.Region, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-") != "" {
		return errors.New("with no endpoint, the offsite region takes letters, digits and hyphens only")
	}
	return nil
}

// Every disk the product mounts for backups, whether or not the schedule names it.
var drManagedBundleGlob = "/mnt/olivares-backups/*/*.drbundle"

// The recovery secret is generated on the data volume, never baked into an image
// or included among the sealed signing keys. A link publishes it without replacing
// an existing key; an interrupted write cannot publish a partial secret.
func (s *Server) prepareRecoveryKey(allowCreate bool) error {
	path := s.drSvc.cfg.PassphraseFile
	if !s.drSvc.autoRecoveryKey {
		_, err := s.drSchedulePassphrase()
		return err
	}
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			return errors.New("appliance recovery key must be a regular file with mode 0600")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if err != nil || len(key) != 32 {
			return errors.New("appliance recovery key must encode 32 bytes")
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if !allowCreate {
		return errors.New("appliance recovery key is missing; restore the original key")
	}
	// Appliance bundles are sealed with this key from the first boot, so they must
	// remain recoverable with it. Another install's earlier bundles were sealed with
	// an operator passphrase and are unaffected by a new key.
	patterns := []string{filepath.Join(s.drSvc.cfg.BackupDir, "*.drbundle"), drManagedBundleGlob}
	if !s.drSvc.cfg.Appliance {
		patterns = nil
	}
	for _, pattern := range patterns {
		bundles, err := filepath.Glob(pattern)
		if err != nil {
			return err
		}
		if len(bundles) != 0 {
			return errors.New("recovery key is missing while backups exist; restore the original key")
		}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("generate recovery key: %w", err)
	}
	enc := []byte(base64.StdEncoding.EncodeToString(raw))
	clear(raw)
	err := secure.CreateSecretFile(path, enc)
	clear(enc)
	if err != nil {
		return fmt.Errorf("publish recovery key: %w", err)
	}
	return nil
}

// replicateScheduledBackup copies the bundle offsite and applies the offsite GFS
// policy, unless prune is false. It returns the bucket's Object Lock state (see drSchedule.OffsiteLock),
// "" when no client was built, alongside the copy's outcome.
func (s *Server) replicateScheduledBackup(ctx context.Context, o *drOffsite, path string, now time.Time, prune bool) (string, error) {
	if s.secretStore == nil {
		return "", errSecretStoreUnavailable
	}
	raw, err := s.secretStore.Resolve(ctx, auth.GlobalSecretScope, strings.TrimPrefix(o.CredentialRef, "store:"))
	if err != nil {
		return "", fmt.Errorf("resolve offsite credential: %w", err)
	}
	var credentials struct {
		AccessKeyID     string `json:"access_key_id"`
		SecretAccessKey string `json:"secret_access_key"`
		SessionToken    string `json:"session_token"`
	}
	if json.Unmarshal(raw, &credentials) != nil {
		return "", errors.New("offsite credential must contain access_key_id and secret_access_key JSON fields")
	}
	client, err := dr.NewOffsiteClient(dr.OffsiteConfig{Endpoint: o.Endpoint, Bucket: o.Bucket, Region: o.Region, Prefix: o.Prefix, AccessKeyID: credentials.AccessKeyID, SecretAccessKey: credentials.SecretAccessKey, SessionToken: credentials.SessionToken})
	if err != nil {
		return "", err
	}
	lock := offsiteLockState(ctx, client)
	f, err := os.Open(path)
	if err != nil {
		return lock, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return lock, err
	}
	name := filepath.Base(path)
	if err := client.Put(ctx, name, f, info.Size()); err != nil {
		return lock, err
	}
	p := dr.GFSPolicy{Daily: o.GFS.Daily, Weekly: o.GFS.Weekly, Monthly: o.GFS.Monthly, Yearly: o.GFS.Yearly, KeepLast: o.GFS.KeepLast}
	if p.IsZero() || !prune {
		return lock, nil
	}
	metas, err := client.RetentionBundles(ctx)
	if err != nil {
		return lock, err
	}
	for _, old := range dr.PlanGFS(metas, p, now).Delete {
		if old.Name == name {
			continue
		}
		if err := client.Delete(ctx, old.Name); err != nil {
			// A write-only credential is refused here by design: record the attempt,
			// since a delete from this server is what a stolen credential would try.
			s.auditOffsiteDeleteFailed(ctx, o, old.Name, err)
			return lock, fmt.Errorf("offsite retention: %w", err)
		}
	}
	return lock, nil
}

// offsiteLockState names the bucket's Object Lock for drSchedule.OffsiteLock.
func offsiteLockState(ctx context.Context, client *dr.OffsiteClient) string {
	st, err := client.LockStatus(ctx)
	switch {
	case err != nil:
		return "unknown"
	case !st.Enabled:
		return "none"
	case st.DefaultMode == "":
		return "no_default"
	default:
		return strings.ToLower(st.DefaultMode)
	}
}

func (s *Server) auditOffsiteDeleteFailed(ctx context.Context, o *drOffsite, object string, cause error) {
	err := s.st.Mutate(ctx, model.SystemTenantID, func(sc store.Scope) error {
		_, err := sc.Audit().Append(ctx, model.AuditDraft{Actor: drScheduleActor, ActorKind: "system", Action: "dr.offsite.delete_failed", Meta: map[string]any{"bucket": o.Bucket, "prefix": o.Prefix, "object": object, "error": cause.Error()}})
		return err
	})
	if err != nil {
		s.log.Error("dr: could not audit a failed offsite delete", "object", object, "err", err)
	}
}

func (s *Server) runDueVerification(ctx context.Context, now time.Time) (bool, error) {
	now = now.UTC()
	sched := s.drSvc.scheduleSnapshot()
	if sched.VerifyCron == "" {
		return false, nil
	}
	spec, err := cron.Parse(sched.VerifyCron)
	if err != nil {
		return false, fmt.Errorf("stored verify_cron is invalid: %w", err)
	}
	var last time.Time
	if sched.LastVerify != "" {
		last, err = time.Parse(time.RFC3339, sched.LastVerify)
		if err != nil {
			return false, fmt.Errorf("stored verification instant is invalid: %w", err)
		}
	}
	if last.IsZero() {
		last = sched.firstDueAfter(now)
	}
	due := spec.DueSince(last, now)
	if !due && !sched.retriesVerification() {
		return false, nil
	}
	if sched.waitsForFirstBackup(now) {
		return false, nil // stays due, so it runs after that backup
	}
	sched.LastVerify = now.Format(time.RFC3339)
	sched.LastVerifyStatus = drJobRunning
	sched.LastVerifyError = ""
	sched.LastVerifyFailureReason = ""
	sched.LastVerifyRTOMillis = 0
	sched.LastVerifyBundle = sched.LastBundle
	sched.LastVerifyUnknownContent = nil
	sched.LastVerifyRetry = !due
	if err := s.saveDRSchedule(ctx, sched); err != nil {
		return false, fmt.Errorf("claim verification: %w", err)
	}
	s.drSvc.setSchedule(func(d *drSchedule) { *d = sched })
	started := time.Now()
	unknown, verifyErr := s.verifyScheduledBundles(ctx, sched.LastVerifyBundle)
	sched.LastVerifyStatus = drJobCompleted
	switch {
	case verifyErr != nil && ctx.Err() != nil:
		sched.LastVerifyStatus = drJobFailed
		sched.LastVerifyFailureReason = drFailureInterrupted
		sched.LastVerifyError = stoppedDuring("restore test", sched.LastVerifyRetry)
	case verifyErr != nil:
		sched.LastVerifyStatus = drJobFailed
		sched.LastVerifyError = verifyErr.Error()
	case len(unknown) > 0:
		sched.LastVerifyStatus = drJobFailed
		sched.LastVerifyFailureReason = drFailureUnknownContent
		sched.LastVerifyUnknownContent = unknown
		sched.LastVerifyError = fmt.Sprintf("the ledger restores, but the bundle does not carry undeclared content of the data directory: %s", strings.Join(unknown, ", "))
		sched.LastVerifyRTOMillis = time.Since(started).Milliseconds()
	default:
		sched.LastVerifyRTOMillis = time.Since(started).Milliseconds()
	}
	saveCtx, cancel := afterStop(ctx)
	defer cancel()
	if err := s.persistDRSchedule(saveCtx, sched, "dr.verify."+sched.LastVerifyStatus); err != nil {
		sched.LastVerifyStatus = drJobFailed
		sched.LastVerifyError = "verification result could not be audited or persisted"
		s.drSvc.setSchedule(func(d *drSchedule) { *d = sched })
		// If only the audit append failed, retain a durable failure rather than a
		// permanently running claim. This never certifies an unaudited restore test.
		saveErr := s.saveDRSchedule(saveCtx, sched)
		return false, errors.Join(verifyErr, fmt.Errorf("record verification: %w", err), saveErr)
	}
	s.drSvc.setSchedule(func(d *drSchedule) { *d = sched })
	if sched.rtoExceeded() {
		s.alertRTOExceeded(ctx)
	}
	return verifyErr == nil, verifyErr
}

// rtoExceeded reports whether the last completed restore test took longer than
// the operator's RTO target.
func (d drSchedule) rtoExceeded() bool {
	return drVerifyRestored(d) && d.RTOMinutes > 0 &&
		d.LastVerifyRTOMillis > int64(d.RTOMinutes)*60_000
}

// alertRTOExceeded raises a dr_rto_exceeded finding in every organization, the
// stream notification routes match on. The finding is estate-level and an
// organization (or the route that forwards it) can read it, so it names neither
// the bundle nor the timings: those are in the system-tenant ledger event that
// persistDRSchedule sealed and on the Backups schedule. A failed alert is logged,
// never swallowed into the test's verdict.
func (s *Server) alertRTOExceeded(ctx context.Context) {
	if s.drSvc.cfg.Alert == nil {
		return
	}
	var orgs []model.Org
	var authoritative bool
	if err := s.st.System(ctx, func(sys store.SystemScope) (err error) {
		orgs, authoritative, err = sys.ListOrgsVisible(ctx)
		return err
	}); err != nil {
		s.log.Error("dr: could not list organizations to alert on an exceeded RTO", "err", err)
		return
	}
	if !authoritative {
		s.log.Warn("dr: the organization list is not authoritative, so the RTO alert reaches only the organizations this role can see")
	}
	for _, o := range orgs {
		if o.TenantID == model.SystemTenantID {
			continue
		}
		if err := s.drSvc.cfg.Alert(ctx, o.TenantID, drRTOAlertTitle); err != nil {
			s.log.Error("dr: the RTO alert could not be published", "tenant", o.TenantID, "err", err)
		}
	}
}

// drRTOAlertTitle is the organization-visible text of the exceeded-RTO finding.
const drRTOAlertTitle = "The scheduled DR restore test took longer than the RTO target"

// drNoBackupToVerify is how a restore test with no scheduled bundle fails. Stored schedules
// hold it (failedBeforeFirstBackup), so it does not change.
const drNoBackupToVerify = "no completed scheduled backup to verify"

// verifyScheduledBundles restores the named scheduled bundle in scratch and re-verifies its
// ledger. unknown are the paths of the data directory the bundle names as content no version
// of the server declares, which it does not carry (dr.Manifest.UnknownContent).
func (s *Server) verifyScheduledBundles(ctx context.Context, name string) (unknown []string, err error) {
	pass, err := s.drSchedulePassphrase()
	if err != nil {
		return nil, err
	}
	if name == "" {
		return nil, errors.New(drNoBackupToVerify)
	}
	if filepath.Base(name) != name || !strings.HasSuffix(name, ".drbundle") {
		return nil, errors.New("stored scheduled bundle name is invalid")
	}
	// Manual backups may use different operator-held passphrases. The unattended
	// restore test checks the last scheduled restore point with its configured key.
	unknown, err = s.verifyScheduledBundle(ctx, s.drSvc.bundlePath(name), pass)
	if err != nil {
		return nil, fmt.Errorf("verify scheduled backup %s: %w", name, err)
	}
	return unknown, nil
}

func (s *Server) verifyScheduledBundle(ctx context.Context, path, pass string) ([]string, error) {
	pin, err := s.drSvc.openBackupDirectory()
	if err != nil {
		return nil, err
	}
	defer pin.Close()
	if filepath.Dir(path) == pin.Target {
		path = filepath.Join(pin.Path, filepath.Base(path))
	}
	work, err := os.MkdirTemp(pin.Path, "verify-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := os.RemoveAll(work); err != nil {
			s.log.Error("dr: verification cleanup failed", "err", err)
		}
	}()
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	m, kdf, err := dr.ExtractBundle(f, work)
	closeErr := f.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	cipher, err := dr.OpenCipher([]byte(pass), kdf)
	if err != nil {
		return nil, err
	}
	if err := dr.VerifyBundleIntegrity(work, m, kdf, cipher, false); err != nil {
		return nil, err
	}
	report, err := verifyBundleScratch(ctx, work, m, cipher, s.signer, s.drSvc.cfg.RegisterSchema)
	if err != nil {
		return nil, err
	}
	if !report.OK {
		return nil, fmt.Errorf("ledger continuity failed: %s", strings.Join(report.Problems, "; "))
	}
	var unknown []string
	for _, n := range m.UnknownContent() {
		unknown = append(unknown, n.Path)
	}
	return unknown, nil
}
