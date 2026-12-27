// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package editionswitch implements the zero-secret root edition switcher (`olivares edition-switch`).
package editionswitch

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

// Fixed package and system paths.
const (
	PaidPackage            = "olivares-business"
	CommunityPackage       = "olivares"
	DefaultLockPath        = "/run/olivares-edition-switch.lock"
	DefaultEtcTrustPath    = "/etc/olivares/license-trust.json"
	DefaultServiceEnvPath  = "/etc/olivares/license-service.env"
	DefaultEnvFilePath     = "/etc/olivares/olivares.env"
	DefaultDataDir         = "/var/lib/olivares"
	DefaultReadinessBudget = 15 * time.Minute
	// maxSwitchPasses bounds how many consecutive reconciliation passes one Run invocation
	// performs when entitlement or doorbell state changes while a switch pass is already running.
	maxSwitchPasses = 3
)

// ErrSymlink is returned when a required credential or trust file is a symbolic link.
var ErrSymlink = errors.New("symbolic link refused")

// errLicenseUnread is a license.key that is there and could not be read: nothing is known of its license.
var errLicenseUnread = errors.New("license.key cannot be read")

// ErrPermission is returned when edition-switch is invoked without root privileges.
var ErrPermission = errors.New("root privileges required")

// Result describes the completed outcome of one switcher run.
type Result struct {
	Status  activation.EditionSwitchStatus
	Skipped bool // true if lock was already held
}

// Config holds injectable dependencies so every security invariant
// is unit-testable without real root or OS package managers.
type Config struct {
	DataDir            string
	RootFS             string // "/" in production; temp dir in tests
	LockPath           string
	EtcTrustPath       string
	ServiceEnvPath     string
	EnvFilePath        string
	EnforceRootOwner   bool
	EUID               func() int
	Now                func() time.Time
	EmbeddedKeys       func() []ed25519.PublicKey
	DetectManager      func() string
	IsPaidInstalled    func(ctx context.Context, manager string) (bool, error)
	LookPath           func(file string) (string, error)
	Exec               func(ctx context.Context, name string, args ...string) (stderr string, err error)
	WaitReady          func(ctx context.Context, dataDir string) error
	AllowMissingPublic bool
	// Output runs a package-manager query (fixed argv, no shell) and returns what it printed. Before it changes any
	// package, the switch asks the package manager which version this server runs and what the channel offers.
	Output func(ctx context.Context, name string, args ...string) (stdout, stderr string, err error)
	// Sleep waits d or until ctx ends (a timer by default): the switch waits for a license that starts
	// within activation.ClockSkew of this server's clock.
	Sleep func(ctx context.Context, d time.Duration) error
}

func (c *Config) defaults() Config {
	out := *c
	if out.DataDir == "" {
		out.DataDir = DefaultDataDir
	}
	if out.RootFS == "" {
		out.RootFS = "/"
	}
	if out.LockPath == "" {
		out.LockPath = DefaultLockPath
	}
	if out.EtcTrustPath == "" {
		out.EtcTrustPath = DefaultEtcTrustPath
	}
	if out.ServiceEnvPath == "" {
		out.ServiceEnvPath = DefaultServiceEnvPath
	}
	if out.EnvFilePath == "" {
		out.EnvFilePath = filepath.Join(out.RootFS, strings.TrimPrefix(DefaultEnvFilePath, "/"))
	}
	if out.LookPath == nil {
		out.LookPath = lookPathWithStandardDirs
	}
	if out.EUID == nil {
		out.EUID = os.Geteuid
	}
	if out.Now == nil {
		out.Now = time.Now
	}
	if out.Sleep == nil {
		out.Sleep = func(ctx context.Context, d time.Duration) error {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-t.C:
				return nil
			}
		}
	}
	if out.EmbeddedKeys == nil {
		out.EmbeddedKeys = func() []ed25519.PublicKey {
			if k := license.DefaultPublicKey(); len(k) == ed25519.PublicKeySize {
				return []ed25519.PublicKey{k}
			}
			return nil
		}
	}
	return out
}

// Run executes the root edition-switch pass (steps 1-9 below), re-checking once a pass finishes
// when license, channel-credential, or doorbell state changed while the pass was running (bounded
// by maxSwitchPasses so continuous churn never loops: a change during the last pass waits for the next ring).
// It NEVER reads `<DataDir>/public/edition-switch.request`, NEVER reads
// `<DataDir>/license-trust.json`, and NEVER creates `<DataDir>/public`.
func Run(ctx context.Context, rawCfg Config) (Result, error) {
	cfg := rawCfg.defaults()

	// Step 2: Require root.
	if cfg.EUID() != 0 {
		return Result{}, ErrPermission
	}

	// Step 1: Exclusive non-blocking lock.
	unlock, acquired, err := tryFileLock(cfg.LockPath)
	if err != nil {
		return Result{}, fmt.Errorf("acquire lock %s: %w", cfg.LockPath, err)
	}
	if !acquired {
		return Result{Skipped: true}, nil
	}
	defer unlock()

	// Confirm /var/lib/olivares/public already exists and is a real directory, not a symlink (root NEVER creates it).
	pubDir := filepath.Join(cfg.DataDir, activation.PublicSubdir)
	if !cfg.AllowMissingPublic {
		dataRoot, err := os.OpenRoot(cfg.DataDir)
		if err != nil {
			return Result{}, fmt.Errorf("open data directory %s: %w", cfg.DataDir, err)
		}
		info, statErr := dataRoot.Lstat(activation.PublicSubdir)
		var pubRoot *os.Root
		var openErr error
		if statErr == nil && info.IsDir() {
			pubRoot, openErr = dataRoot.OpenRoot(activation.PublicSubdir)
			if pubRoot != nil {
				_ = pubRoot.Close()
			}
		}
		_ = dataRoot.Close()
		if statErr != nil {
			return Result{}, fmt.Errorf("public directory %s must already exist (SELinux label preservation): %w", pubDir, statErr)
		}
		if !info.IsDir() {
			return Result{}, fmt.Errorf("public path %s is not a directory (symlink refused)", pubDir)
		}
		if openErr != nil {
			return Result{}, fmt.Errorf("open public directory %s: %w", pubDir, openErr)
		}
	}

	writeStatus := func(st activation.EditionSwitchStatus) {
		st.UpdatedAt = cfg.Now().UTC()
		_ = activation.WriteEditionSwitchStatus(cfg.DataDir, st)
	}

	for pass := 1; pass <= maxSwitchPasses; pass++ {
		before := snapshotSwitchInputs(cfg.DataDir)
		res, terminalStatus, passErr := runSwitchPass(ctx, cfg, writeStatus)
		after := snapshotSwitchInputs(cfg.DataDir)
		if pass < maxSwitchPasses && ctx.Err() == nil && before != after {
			continue
		}
		if terminalStatus != nil {
			writeStatus(*terminalStatus)
		}
		return res, passErr
	}
	return Result{}, nil
}

type fileFingerprint struct {
	present bool
	kind    string
	digest  [sha256.Size]byte
}

type doorbellFingerprint struct {
	present bool
	modNano int64
	size    int64
}

type switchInputSnapshot struct {
	license        fileFingerprint
	channelToken   fileFingerprint
	licenseChanged doorbellFingerprint
}

// snapshotSwitchInputs records a compact fingerprint of entitlement and doorbell state without
// following symlinks and without reading the doorbell's contents.
func snapshotSwitchInputs(dataDir string) switchInputSnapshot {
	var snap switchInputSnapshot
	fingerprintFile := func(path string, maxBytes int64) fileFingerprint {
		raw, err := readRegularNoFollow(path, maxBytes)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return fileFingerprint{present: false, kind: "absent"}
			}
			if errors.Is(err, ErrSymlink) {
				return fileFingerprint{present: true, kind: "symlink"}
			}
			return fileFingerprint{present: true, kind: "error"}
		}
		return fileFingerprint{
			present: true,
			kind:    "regular",
			digest:  sha256.Sum256(raw),
		}
	}
	_ = activation.ReadLocked(dataDir, func() error {
		snap.license = fingerprintFile(filepath.Join(dataDir, "license.key"), license.MaxLicenseBlobBytes)
		snap.channelToken = fingerprintFile(filepath.Join(dataDir, activation.ChannelCredentialFile), 4096)
		return nil
	})
	statDoorbell := func(name string) doorbellFingerprint {
		info, err := os.Lstat(filepath.Join(dataDir, activation.PublicSubdir, name))
		if err != nil {
			return doorbellFingerprint{}
		}
		return doorbellFingerprint{
			present: true,
			modNano: info.ModTime().UnixNano(),
			size:    info.Size(),
		}
	}
	snap.licenseChanged = statDoorbell(activation.LicenseChangedFile)
	return snap
}

func runSwitchPass(ctx context.Context, cfg Config, writeStatus func(activation.EditionSwitchStatus)) (Result, *activation.EditionSwitchStatus, error) {
	now := cfg.Now().UTC()

	writeStatus(activation.EditionSwitchStatus{
		Phase:   activation.SwitchPhaseChecking,
		Message: "Checking license and package channel credential.",
	})

	manager := ""
	if cfg.DetectManager != nil {
		manager = cfg.DetectManager()
	}

	paidInstalled := false
	if manager != "" && cfg.IsPaidInstalled != nil {
		paidInstalled, _ = cfg.IsPaidInstalled(ctx, manager)
	}

	// Step 5: Verify /var/lib/olivares/license.key AND /var/lib/olivares/channel-credential.tok
	// strictly against compiled-in release key + optional root-owned /etc/olivares/license-trust.json.
	keys, hasEtcTrust, err := loadStrictTrustKeys(cfg)
	if err != nil {
		_, _ = closeChannel(cfg.RootFS, manager, channelOffReason(cfg.DataDir, err))
		st := activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseFailed,
			ErrorCode: activation.SwitchErrLicenseUntrusted,
			Message:   sanitizeSummary(err.Error()),
		}
		return Result{Status: st}, &st, err
	}

	verified, errCode, verifyErr := verifyLocalCredentials(cfg.DataDir, keys, now)
	// A license that starts a little after this server's clock (the license service signs at its own
	// clock) is waited for; one that starts later than activation.ClockSkew is reported with the
	// clock's error. Neither is missing nor expired: the entitled channel stays.
	if errCode == activation.SwitchErrLicenseNotYetValid && verified.notBefore.Sub(now) <= activation.ClockSkew {
		if err := cfg.Sleep(ctx, verified.notBefore.Sub(now)); err != nil {
			return Result{}, nil, err
		}
		now = cfg.Now().UTC()
		verified, errCode, verifyErr = verifyLocalCredentials(cfg.DataDir, keys, now)
	}
	if errCode == activation.SwitchErrActivationLocked {
		// The license and its credential could not be read as one writer left them: nothing is known
		// of them, so nothing is removed. The next license change rings the switcher again.
		st := activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseFailed,
			ErrorCode: errCode,
			Message: sanitizeSummary("The license could not be read under this server's activation lock (" + verifyErr.Error() + "). " +
				"The package channel is kept; run `sudo olivares edition-switch` again in a minute."),
		}
		return Result{Status: st}, &st, verifyErr
	}
	if errCode == activation.SwitchErrChannelCredentialInvalid {
		// The license is valid: its package channel stays configured, whatever its credential says.
		// The engine asks the license service for a fresh credential and rings again.
		st := activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseFailed,
			Edition:   verified.edition,
			ErrorCode: errCode,
			Message: sanitizeSummary("The license is valid, but its package channel credential is not (" + verifyErr.Error() + "). " +
				"The package channel is kept; the server asks the license service for a fresh credential at its next renewal."),
		}
		if hasNoPackageChannel(cfg.DataDir) {
			// A license no activation key brought, as an offline one: no switch was to be made, so none failed.
			st = activation.EditionSwitchStatus{
				Phase:   activation.SwitchPhaseIdle,
				Edition: verified.edition,
				Message: "This license has no package channel credential, so this server does not switch its package by itself.",
			}
		}
		return Result{Status: st}, &st, verifyErr
	}
	if errCode == activation.SwitchErrLicenseNotYetValid {
		st := activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseFailed,
			ErrorCode: errCode,
			Message: sanitizeSummary(fmt.Sprintf("The license starts at %s and this server's clock reads %s: the clock is about %s behind the license service's. "+
				"The package channel is kept; turn on time synchronization (timedatectl set-ntp true) or set the clock.",
				verified.notBefore.UTC().Format(time.RFC3339), now.Format(time.RFC3339), activation.AboutDuration(verified.notBefore.Sub(now)))),
		}
		return Result{Status: st}, &st, verifyErr
	}
	if verifyErr != nil {
		// On olivares-business or still on Community, a license that is absent, expired or invalid ends the package
		// channel, and olivares-business is NEVER uninstalled.
		off, err := closeChannel(cfg.RootFS, manager, channelOffReason(cfg.DataDir, verifyErr))
		if err != nil {
			// The engine asks again at its next renewal check while the switch has not ended well.
			err = fmt.Errorf("end the licensed package channel: %w", err)
			st := activation.EditionSwitchStatus{
				Phase:     activation.SwitchPhaseFailed,
				ErrorCode: errCode,
				Message:   sanitizeSummary(err.Error()),
			}
			return Result{Status: st}, &st, err
		}
		if errCode == activation.SwitchErrLicenseMissingOrExpired && !errors.Is(verifyErr, errLicenseUnread) {
			// The license was taken away or its term ended: ending the channel was the whole work, and nothing failed.
			channel := "it has no licensed package channel"
			if off {
				channel = "its licensed package channel is off, and the channel's file says why"
			}
			st := activation.EditionSwitchStatus{
				Phase:   activation.SwitchPhaseIdle,
				Message: "No license is in effect on this server: " + channel + ".",
			}
			if paidInstalled {
				st.Message += " The olivares-business package stays installed."
				return Result{Status: st}, &st, nil
			}
			// The error stays for whoever asked for a switch by hand.
			return Result{Status: st}, &st, verifyErr
		}
		st := activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseFailed,
			ErrorCode: errCode,
			Message:   sanitizeSummary(verifyErr.Error()),
		}
		return Result{Status: st}, &st, verifyErr
	}

	// Step 6: Resolve origin (hardcoded production default; overridable ONLY by root-owned /etc/olivares/license-service.env).
	origin, err := resolveRootOrigin(cfg, hasEtcTrust)
	if err != nil {
		st := activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseFailed,
			Edition:   verified.edition,
			ErrorCode: activation.SwitchErrOriginInvalid,
			Message:   sanitizeSummary(err.Error()),
		}
		return Result{Status: st}, &st, err
	}

	if manager == "" {
		st := activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseFailed,
			Edition:   verified.edition,
			ErrorCode: activation.SwitchErrUnsupportedPackageManager,
			Message:   "No supported package manager (apt, dnf, zypper) detected.",
		}
		return Result{Status: st}, &st, errors.New(st.Message)
	}

	// Step 4: Already on olivares-business -> sync root-only channel auth and exit 0.
	if paidInstalled {
		if err := writeChannel(cfg.RootFS, manager, origin, verified.channelToken, hasEtcTrust); err != nil {
			st := activation.EditionSwitchStatus{
				Phase:     activation.SwitchPhaseFailed,
				Edition:   verified.edition,
				ErrorCode: activation.SwitchErrPackageSwapFailed,
				Message:   sanitizeSummary(err.Error()),
			}
			return Result{Status: st}, &st, err
		}
		st := activation.EditionSwitchStatus{
			Phase:   activation.SwitchPhaseDone,
			Edition: verified.edition,
			Message: "Licensed package active; package channel credential synced.",
		}
		return Result{Status: st}, &st, nil
	}

	// Pre-check pre-migration snapshot prerequisites BEFORE configuring the
	// channel or invoking the package manager. Package managers can remove
	// Community before or despite a paid package script refusal, so refusing
	// here keeps Community installed, configured, and serving.
	if err := checkPostgresSnapshotReady(cfg); err != nil {
		st := activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseFailed,
			Edition:   verified.edition,
			ErrorCode: activation.SwitchErrPackageSwapFailed,
			Message:   sanitizeSummary(err.Error()),
		}
		return Result{Status: st}, &st, err
	}

	// Step 7: Write private package channel (`configuring_channel`).
	writeStatus(activation.EditionSwitchStatus{
		Phase:   activation.SwitchPhaseConfiguringChannel,
		Edition: verified.edition,
		Message: "Configuring signed package channel.",
	})
	if err := writeChannel(cfg.RootFS, manager, origin, verified.channelToken, hasEtcTrust); err != nil {
		st := activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseFailed,
			Edition:   verified.edition,
			ErrorCode: activation.SwitchErrPackageSwapFailed,
			Message:   sanitizeSummary(err.Error()),
		}
		return Result{Status: st}, &st, err
	}

	// Step 8: Swap Community package -> hardcoded `olivares-business` via direct execve.
	writeStatus(activation.EditionSwitchStatus{
		Phase:   activation.SwitchPhaseInstalling,
		Edition: verified.edition,
		Message: "Installing olivares-business from the signed package channel.",
	})
	if errCode, err := runPackageSwap(ctx, cfg, manager, verified.edition); err != nil {
		st := Failed(verified.edition, errCode, err.Error())
		return Result{Status: st}, &st, err
	}

	// Step 9: Restart / enable service and wait for /readyz up to 15 min.
	writeStatus(activation.EditionSwitchStatus{
		Phase:   activation.SwitchPhaseRestarting,
		Edition: verified.edition,
		Message: "Starting licensed service and waiting for readiness (first start may take several minutes).",
	})
	if cfg.Exec != nil {
		_, _ = cfg.Exec(ctx, "systemctl", "enable", "--now", "olivares")
	}
	if cfg.WaitReady != nil {
		if err := cfg.WaitReady(ctx, cfg.DataDir); err != nil {
			st := activation.EditionSwitchStatus{
				Phase:     activation.SwitchPhaseFailed,
				Edition:   verified.edition,
				ErrorCode: activation.SwitchErrReadinessTimeout,
				Message:   sanitizeSummary(err.Error()),
			}
			return Result{Status: st}, &st, err
		}
	}

	st := activation.EditionSwitchStatus{
		Phase:   activation.SwitchPhaseDone,
		Edition: verified.edition,
		Message: "Licensed package active on this server.",
	}
	return Result{Status: st}, &st, nil
}

type verifiedCreds struct {
	edition      string
	channelToken string
	instanceID   string
	exp          time.Time
	// notBefore is when a license that is not valid yet starts (SwitchErrLicenseNotYetValid).
	notBefore time.Time
}

// VerifiedChannel is the cryptographically verified package channel material read from DataDir.
// Shared by both `olivares edition-switch` and `olivares-entitled-repo` so both enforce the exact
// same trust rules (O_NOFOLLOW, compiled-in release key, root-owned /etc/olivares/ overrides only).
type VerifiedChannel struct {
	Edition      string
	Origin       string
	ChannelToken string
	InstanceID   string
	ExpiresAt    time.Time
}

// HasV2ActivationState reports whether DataDir holds key activation state (`activation-refresh.json`
// and `channel-credential.tok`). Missing files return (false, nil).
func HasV2ActivationState(dataDir string) bool {
	if _, err := os.Lstat(filepath.Join(dataDir, activation.RefreshStateFile)); err != nil {
		return false
	}
	if _, err := os.Lstat(filepath.Join(dataDir, activation.ChannelCredentialFile)); err != nil {
		return false
	}
	return true
}

// VerifyV2Channel validates license.key, channel-credential.tok, and the trusted origin.
func VerifyV2Channel(rawCfg Config) (VerifiedChannel, error) {
	cfg := rawCfg.defaults()
	keys, hasEtcTrust, err := loadStrictTrustKeys(cfg)
	if err != nil {
		return VerifiedChannel{}, err
	}
	verified, _, err := verifyLocalCredentials(cfg.DataDir, keys, cfg.Now())
	if err != nil {
		return VerifiedChannel{}, err
	}
	origin, err := resolveRootOrigin(cfg, hasEtcTrust)
	if err != nil {
		return VerifiedChannel{}, err
	}
	return VerifiedChannel{
		Edition:      verified.edition,
		Origin:       origin,
		ChannelToken: verified.channelToken,
		InstanceID:   verified.instanceID,
		ExpiresAt:    verified.exp,
	}, nil
}

func loadStrictTrustKeys(cfg Config) ([]ed25519.PublicKey, bool, error) {
	keys := append([]ed25519.PublicKey(nil), cfg.EmbeddedKeys()...)
	hasEtcTrust := false
	// Optional sandbox trust ONLY from root-owned non-symlink /etc/olivares/license-trust.json.
	// NEVER read /var/lib/olivares/license-trust.json!
	if cfg.EtcTrustPath != "" {
		raw, err := readRootOwnedNoFollow(cfg.EtcTrustPath, 64<<10, cfg.EnforceRootOwner)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				return nil, false, fmt.Errorf("refusing untrusted %s: %w", cfg.EtcTrustPath, err)
			}
		} else {
			doc, err := license.DecodeTrustDocument(raw)
			if err != nil {
				return nil, false, fmt.Errorf("parse %s: %w", cfg.EtcTrustPath, err)
			}
			kr, err := doc.Apply(nil)
			if err != nil {
				return nil, false, fmt.Errorf("keyring from %s: %w", cfg.EtcTrustPath, err)
			}
			for _, entry := range kr.Keys() {
				if entry.State == license.KeyStateCurrent && len(entry.PublicKey) == ed25519.PublicKeySize {
					keys = append(keys, entry.PublicKey)
				}
			}
			hasEtcTrust = true
		}
	}
	if len(keys) == 0 {
		return nil, hasEtcTrust, errors.New("no trusted license signing key configured")
	}
	return keys, hasEtcTrust, nil
}

// hasNoPackageChannel tells a license that never had a package channel credential from one that lost
// it: a key activation, which gets the credential and renews it, leaves its state file.
func hasNoPackageChannel(dataDir string) bool {
	for _, path := range []string{
		filepath.Join(dataDir, activation.ChannelCredentialFile),
		filepath.Join(dataDir, activation.RefreshStateFile),
	} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	return true
}

func verifyLocalCredentials(dataDir string, keys []ed25519.PublicKey, now time.Time) (verifiedCreds, string, error) {
	licPath := filepath.Join(dataDir, "license.key")
	tokPath := filepath.Join(dataDir, activation.ChannelCredentialFile)

	// The two files as one writer left them: the engine and `olivares activate` replace them under
	// the activation's lock.
	var licBytes, tokBytes []byte
	var licErr, tokErr error
	if err := activation.ReadLocked(dataDir, func() error {
		licBytes, licErr = readRegularNoFollow(licPath, license.MaxLicenseBlobBytes)
		tokBytes, tokErr = readRegularNoFollow(tokPath, 4096)
		return nil
	}); err != nil {
		return verifiedCreds{}, activation.SwitchErrActivationLocked, err
	}
	if licErr != nil {
		if errors.Is(licErr, ErrSymlink) {
			return verifiedCreds{}, activation.SwitchErrLicenseSymlink, fmt.Errorf("license.key is a symbolic link")
		}
		if !errors.Is(licErr, fs.ErrNotExist) {
			return verifiedCreds{}, activation.SwitchErrLicenseMissingOrExpired, fmt.Errorf("%w: %w", errLicenseUnread, licErr)
		}
		return verifiedCreds{}, activation.SwitchErrLicenseMissingOrExpired, fmt.Errorf("read license.key: %w", licErr)
	}
	if errors.Is(tokErr, ErrSymlink) {
		return verifiedCreds{}, activation.SwitchErrLicenseSymlink, fmt.Errorf("channel-credential.tok is a symbolic link")
	}

	blob := strings.TrimSpace(string(licBytes))
	token := strings.TrimSpace(string(tokBytes))
	if blob == "" {
		return verifiedCreds{}, activation.SwitchErrLicenseMissingOrExpired, errors.New("license is empty")
	}

	// Verify license.key against strict compiled-in/root keyring (handles both CredentialV3 and legacy v2).
	var verified license.Verified
	verifiedOK := false
	for _, pub := range keys {
		v, err := license.VerifyEnvelope(blob, pub)
		if err == nil {
			verified = v
			verifiedOK = true
			break
		}
	}
	if !verifiedOK {
		return verifiedCreds{}, activation.SwitchErrLicenseUntrusted, errors.New("license.key failed signature verification against embedded release key")
	}
	st := verified.Status(now)
	if st != license.StatusValid && st != license.StatusGrace {
		if verified.IsCredentialV3() && now.Before(verified.Credential.NotBefore) {
			return verifiedCreds{notBefore: verified.Credential.NotBefore}, activation.SwitchErrLicenseNotYetValid,
				fmt.Errorf("license is not valid yet at this server's clock (it starts at %s)", verified.Credential.NotBefore.UTC().Format(time.RFC3339))
		}
		return verifiedCreds{}, activation.SwitchErrLicenseMissingOrExpired, fmt.Errorf("license is not currently valid (%s)", st)
	}
	edition := strings.ToLower(strings.TrimSpace(verified.Edition(st)))
	if edition != license.EditionEngineer && edition != license.EditionBusiness && edition != license.EditionEnterprise {
		return verifiedCreds{}, activation.SwitchErrLicenseMissingOrExpired, fmt.Errorf("license grants no paid edition (%q)", edition)
	}

	// From here the license is valid and grants a paid edition: whatever is wrong with the channel
	// credential, the channel is not this run's to remove (SwitchErrChannelCredentialInvalid).
	valid := verifiedCreds{edition: edition}
	if tokErr != nil || token == "" {
		return valid, activation.SwitchErrChannelCredentialInvalid, fmt.Errorf("read channel-credential.tok: %w", errors.Join(tokErr, errors.New("no channel credential")))
	}
	// Verify compact och2 channel token against strict compiled-in/root keyring.
	chClaims, err := activation.VerifyChannelToken(token, keys, now)
	if err != nil {
		return valid, activation.SwitchErrChannelCredentialInvalid, fmt.Errorf("channel-credential.tok invalid or expired: %w", err)
	}

	// Cross-bind channel token to license.key deployment_id and paid edition.
	if verified.IsCredentialV3() && verified.Credential.Deployment != "" && chClaims.Subject != verified.Credential.Deployment {
		return valid, activation.SwitchErrChannelCredentialInvalid, errors.New("channel token subject does not match license deployment_id")
	}
	if !activation.SetMatchesEdition(chClaims.Set, edition) {
		return valid, activation.SwitchErrChannelCredentialInvalid, fmt.Errorf("channel token set %q does not match license edition %q", chClaims.Set, edition)
	}
	if !(activation.PackageCredential{Username: "license", Password: token}).Valid() {
		return valid, activation.SwitchErrChannelCredentialInvalid, errors.New("channel token fails PackageCredential validation")
	}

	return verifiedCreds{
		edition:      edition,
		channelToken: token,
		instanceID:   chClaims.Subject,
		exp:          time.Unix(chClaims.ExpiresAt, 0).UTC(),
	}, "", nil
}

func resolveRootOrigin(cfg Config, allowLoopbackHTTP bool) (string, error) {
	origin := activation.DefaultBaseURL
	if cfg.ServiceEnvPath != "" {
		raw, err := readRootOwnedNoFollow(cfg.ServiceEnvPath, 16<<10, cfg.EnforceRootOwner)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				return "", fmt.Errorf("refusing %s: %w", cfg.ServiceEnvPath, err)
			}
		} else {
			for _, line := range strings.Split(string(raw), "\n") {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" || strings.HasPrefix(trimmed, "#") {
					continue
				}
				k, v, ok := strings.Cut(trimmed, "=")
				if !ok || strings.TrimSpace(k) != activation.EnvBaseURL {
					continue
				}
				val := strings.Trim(strings.TrimSpace(v), `"'`)
				if val != "" {
					origin = val
				}
			}
		}
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid license service origin %q", origin)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !allowLoopbackHTTP || !license.LoopbackHTTPHost(u.Hostname()) {
			return "", fmt.Errorf("non-https license service origin %q refused: plain http is accepted only for a loopback address (127.0.0.0/8 or ::1, never a name) on a host whose root opted into local testing", origin)
		}
	default:
		return "", fmt.Errorf("unsupported origin scheme %q", u.Scheme)
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), nil
}

func writeChannel(rootFS, manager, origin, channelToken string, allowLoopbackHTTP bool) error {
	files, err := entitledrepo.ChannelFilesForOrigin(manager, origin, "license", channelToken, allowLoopbackHTTP)
	if err != nil {
		return err
	}
	for _, f := range files {
		dst := filepath.Join(rootFS, strings.TrimPrefix(f.Path, "/"))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp-*")
		if err != nil {
			return err
		}
		tmpName := tmp.Name()
		if err := tmp.Chmod(os.FileMode(f.Mode)); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			return err
		}
		if _, err := tmp.Write(f.Content); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			return err
		}
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			return err
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmpName)
			return err
		}
		if err := os.Rename(tmpName, dst); err != nil {
			_ = os.Remove(tmpName)
			return err
		}
	}
	return nil
}

// closeChannel ends the licensed package channel of this host. With a reason it turns the channel off
// (entitledrepo.TurnChannelOff): the package manager goes on without it, and the file says why and what turns it on
// again. The separate credential file of apt and zypper goes; a repository that is off asks for none. Without a reason
// somebody took the license away on purpose, so the files are removed. A file that cannot be edited is removed as well:
// one left on makes every apt or zypper refresh of the host fail. off reports that the repository file stays, turned off.
func closeChannel(rootFS, manager, reason string) (off bool, failed error) {
	for i, p := range entitledrepo.ChannelPaths(manager) {
		path := filepath.Join(rootFS, strings.TrimPrefix(p, "/"))
		if i == 0 && reason != "" { // the repository file; the others hold the credential
			if _, err := entitledrepo.TurnChannelOff(manager, path, reason); err == nil {
				_, err := os.Lstat(path)
				off = err == nil
				continue
			}
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = errors.Join(failed, err)
		}
	}
	return off, failed
}

// channelOffReason is what the channel file says when cause ended the license: "" when the license was taken away on
// purpose, by `olivares deactivate` or `olivares license uninstall`.
func channelOffReason(dataDir string, cause error) string {
	if !errors.Is(cause, fs.ErrNotExist) {
		return "the license on this server is not in effect (" + cause.Error() + "). `sudo olivares activate`, or a valid license file, turns the channel on again."
	}
	st, ok, err := activation.ReadRefreshState(dataDir)
	if err != nil || !ok || st == nil || st.State != activation.StateRefused {
		return ""
	}
	if next := activation.RefusalNextStep(st.Reason); next != "" {
		return next
	}
	return "the license service ended this server's activation. `sudo olivares activate` turns the channel on again."
}

// runPackageSwap replaces the Community package with the paid one, never with an older one. Before it changes any
// package it asks the package manager which version of olivares this server runs and which olivares-business the
// channel offers, and compares them with the manager's own rules (dpkg --compare-versions; a versioned capability to dnf
// and zypper): a channel that offers only an older paid package is refused with SwitchErrPaidPackageOlder and nothing
// changes. The first paid release provides olivares without a version, so a dependency floor alone does not stop it.
// The install then names the floor too (the exact candidate to apt, the versioned capability to dnf and zypper), so
// what the manager installs is what was checked.
func runPackageSwap(ctx context.Context, cfg Config, manager, edition string) (string, error) {
	if cfg.Exec == nil || cfg.Output == nil {
		return activation.SwitchErrPackageSwapFailed, errors.New("no package manager executor configured")
	}
	// Direct execve with exact fixed args (zero shell).
	switch manager {
	case entitledrepo.ManagerAPT:
		// -o APT::Get::List-Cleanup=0 is mandatory so scoped update never wipes OS APT lists!
		updateStderr, err := cfg.Exec(ctx, "apt-get", "update",
			"-o", "Dir::Etc::sourcelist="+entitledrepo.APTSources,
			"-o", "Dir::Etc::sourceparts=-",
			"-o", "APT::Get::List-Cleanup=0",
		)
		if err != nil {
			return classifySwapError(updateStderr), fmt.Errorf("apt-get update failed: %w (%s)", err, sanitizeSummary(updateStderr))
		}
		running, code, err := installedVersion(ctx, cfg, "dpkg-query", "-W", "-f=${Version}", CommunityPackage)
		if err != nil {
			return code, err
		}
		out, code, err := query(ctx, cfg, "apt-cache", "policy", PaidPackage)
		if err != nil {
			return code, err
		}
		offered := aptCandidate(out)
		if offered == "" {
			// apt-get update exits 0 when a source cannot be fetched and only warns (W: Failed to fetch …): a channel it
			// could not reach then offers nothing. Its warning, not «offers nothing», is the reason.
			if code := classifySwapError(updateStderr); code != activation.SwitchErrPackageSwapFailed {
				return code, fmt.Errorf("apt-get update could not fetch the entitled package channel (%s)", sanitizeSummary(updateStderr))
			}
			return activation.SwitchErrPackageSwapFailed, fmt.Errorf("the entitled package channel offers no %s package", PaidPackage)
		}
		// dpkg --compare-versions exits 0 when the relation holds and 1 when it does not.
		_, stderr, err := cfg.Output(ctx, "dpkg", "--compare-versions", offered, "lt", running)
		if err == nil {
			return olderThanEngine(offered, running, edition)
		}
		if !isExitCode(err, 1) {
			return activation.SwitchErrPackageSwapFailed, fmt.Errorf("dpkg --compare-versions failed: %w (%s)", err, sanitizeSummary(stderr))
		}
		if stderr, err := cfg.Exec(ctx, "apt-get", "install", "-y",
			"-o", "Dpkg::Options::=--force-confold",
			PaidPackage+"="+offered,
		); err != nil {
			return classifySwapError(stderr), fmt.Errorf("apt-get install failed: %w (%s)", err, sanitizeSummary(stderr))
		}
		return "", nil
	case entitledrepo.ManagerDNF:
		running, code, err := installedVersion(ctx, cfg, "rpm", "-q", "--queryformat", rpmVersionFormat, CommunityPackage)
		if err != nil {
			return code, err
		}
		floor := PaidPackage + " >= " + running
		// -y imports the channel key on the first query, as `dnf swap -y` did: the repository's metadata is signed
		// (repo_gpgcheck), and without it the query stops at the import prompt. --queryformat ends in a newline: DNF 5
		// adds none of its own, DNF 4 adds one (firstLine reads either).
		// skip_if_unavailable=False on the entitled repositories: DNF 5 as Fedora 44 ships it skips a repository it cannot
		// reach and answers nothing with exit 0, which read as a channel offering no package.
		args := []string{"repoquery", "-y", "--refresh", "--quiet", "--latest-limit=1", "--queryformat", "%{evr}\\n"}
		for _, id := range entitledrepo.RepositoryIDs() {
			args = append(args, "--setopt="+id+".skip_if_unavailable=False")
		}
		out, code, err := query(ctx, cfg, "dnf", append(args, PaidPackage)...)
		if err != nil {
			return code, err
		}
		newest := firstLine(out)
		if newest == "" {
			return activation.SwitchErrPackageSwapFailed, fmt.Errorf("the entitled package channel offers no %s package", PaidPackage)
		}
		out, code, err = query(ctx, cfg, "dnf", "repoquery", "-y", "--quiet", "--latest-limit=1", "--queryformat", "%{evr}\\n", "--whatprovides", floor)
		if err != nil {
			return code, err
		}
		if firstLine(out) == "" {
			return olderThanEngine(newest, running, edition)
		}
		if stderr, err := cfg.Exec(ctx, "dnf", "swap", "-y", CommunityPackage, floor); err != nil {
			return classifySwapError(stderr), fmt.Errorf("dnf swap failed: %w (%s)", err, sanitizeSummary(stderr))
		}
		return "", nil
	case entitledrepo.ManagerZypper:
		repoArgs := append([]string{"--non-interactive", "--gpg-auto-import-keys", "refresh"}, entitledrepo.RepositoryIDs()...)
		if stderr, err := cfg.Exec(ctx, "zypper", repoArgs...); err != nil {
			return classifySwapError(stderr), fmt.Errorf("zypper refresh failed: %w (%s)", err, sanitizeSummary(stderr))
		}
		running, code, err := installedVersion(ctx, cfg, "rpm", "-q", "--queryformat", rpmVersionFormat, CommunityPackage)
		if err != nil {
			return code, err
		}
		out, code, err := query(ctx, cfg, "zypper", "--non-interactive", "info", PaidPackage)
		if err != nil {
			return code, err
		}
		newest := zypperInfoVersion(out)
		if newest == "" {
			return activation.SwitchErrPackageSwapFailed, fmt.Errorf("the entitled package channel offers no %s package", PaidPackage)
		}
		floor := PaidPackage + ">=" + running
		// zypper search exits 104 when nothing provides the capability.
		_, stderr, err := cfg.Output(ctx, "zypper", "--non-interactive", "search", "--provides", "--match-exact", floor)
		if isExitCode(err, 104) {
			return olderThanEngine(newest, running, edition)
		}
		if err != nil {
			return classifySwapError(stderr), fmt.Errorf("zypper search failed: %w (%s)", err, sanitizeSummary(stderr))
		}
		if stderr, err := cfg.Exec(ctx, "zypper", "--non-interactive", "install", "--force-resolution", floor); err != nil {
			return classifySwapError(stderr), fmt.Errorf("zypper install failed: %w (%s)", err, sanitizeSummary(stderr))
		}
		return "", nil
	default:
		return activation.SwitchErrUnsupportedPackageManager, fmt.Errorf("unsupported package manager %q", manager)
	}
}

// rpmVersionFormat is the installed package's [epoch:]version, without its release: the paid package of the same
// version carries its own release, which a versioned capability without a release does not compare.
const rpmVersionFormat = "%|EPOCH?{%{EPOCH}:}:{}|%{VERSION}"

// query runs a package-manager query and returns what it printed. A query that fails is classified like a failed swap
// step, before anything changed.
func query(ctx context.Context, cfg Config, name string, args ...string) (string, string, error) {
	stdout, stderr, err := cfg.Output(ctx, name, args...)
	if err != nil {
		return "", classifySwapError(stderr), fmt.Errorf("%s %s failed: %w (%s)", name, args[0], err, sanitizeSummary(stderr))
	}
	return stdout, "", nil
}

// installedVersion asks the package database which version of the Community package this server runs.
func installedVersion(ctx context.Context, cfg Config, name string, args ...string) (string, string, error) {
	out, code, err := query(ctx, cfg, name, args...)
	if err != nil {
		return "", code, err
	}
	v := firstLine(out)
	if v == "" {
		return "", activation.SwitchErrPackageSwapFailed, fmt.Errorf("%s reported no installed %s version", name, CommunityPackage)
	}
	return v, "", nil
}

// firstLine is the first non-empty line of a query's output, trimmed ("" when it printed nothing).
func firstLine(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// aptCandidate reads the version apt would install from `apt-cache policy` (run with LC_ALL=C.UTF-8): the
// "Candidate:" line, or "" when there is none.
func aptCandidate(policy string) string {
	for _, line := range strings.Split(policy, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "Candidate:"); ok {
			if v = strings.TrimSpace(v); v != "(none)" {
				return v
			}
		}
	}
	return ""
}

// zypperInfoVersion reads the "Version" field of `zypper info`: the version zypper would install.
func zypperInfoVersion(info string) string {
	for _, line := range strings.Split(info, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "Version" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func isExitCode(err error, code int) bool {
	var exit interface{ ExitCode() int }
	return errors.As(err, &exit) && exit.ExitCode() == code
}

// olderThanEngine is the refusal: what the channel offers, what this server runs, that nothing changed, and how the
// switch completes once the paid release of this version is published.
func olderThanEngine(offered, running, edition string) (string, error) {
	name := "Olivares AI " + strings.ToUpper(edition[:min(1, len(edition))]) + edition[min(1, len(edition)):]
	return activation.SwitchErrPaidPackageOlder, refusal(fmt.Sprintf("The entitled package channel offers %s %s, older than the Olivares AI Community %s this server runs. "+
		"Nothing was changed, and nothing is needed now: once %s %s is published there, this server switches by itself when its license renews, about twice a day. "+
		"To switch sooner then, run sudo olivares activate (it needs no key) or use Settings › Edition.", PaidPackage, offered, running, name, running))
}

// refusal is an error whose text is a whole sentence for the administrator.
type refusal string

func (r refusal) Error() string { return string(r) }

// Failed is the status of a switch to edition that stopped, for the console and `olivares license status`: code, read
// from reason when it is empty, and reason without a channel token or an activation key. Olivares AI Server makes its
// switch with its own edition step, which leaves this status too.
func Failed(edition, code, reason string) activation.EditionSwitchStatus {
	if code == "" {
		code = classifySwapError(reason)
	}
	return activation.EditionSwitchStatus{
		Phase:     activation.SwitchPhaseFailed,
		Edition:   edition,
		ErrorCode: code,
		Message:   sanitizeSummary(reason),
	}
}

// classifySwapError names what stopped a package manager from its words. A channel token or an activation key among them
// is left out first: its letters name no cause, and by chance they can hold "gpg".
func classifySwapError(stderr string) string {
	lower := strings.ToLower(redactSecrets(stderr))
	switch {
	case containsAny(lower, packageManagerBusy):
		return activation.SwitchErrPackageManagerBusy
	case strings.Contains(lower, "gpg") || strings.Contains(lower, "signature") || strings.Contains(lower, "no_pubkey"):
		return activation.SwitchErrSignatureVerificationFailed
	case containsAny(lower, networkUnreachable):
		return activation.SwitchErrNetworkUnreachable
	default:
		return activation.SwitchErrPackageSwapFailed
	}
}

// packageManagerBusy is how a package manager says another operation holds its lock (LC_ALL=C), lowercased, as
// measured: apt-get with dpkg's frontend lock or the lists lock held (Debian 13, Ubuntu 24.04: exit 100) and zypper
// with the system management lock held (openSUSE Leap 16.0: exit 7). dnf 4 and dnf 5 wait for the lock instead.
var packageManagerBusy = []string{
	"could not get lock",
	"unable to acquire the dpkg frontend lock",
	"system management is locked",
}

// networkUnreachable is how apt, dnf and zypper say the repository could not be reached or did not answer, lowercased:
// a refused connection, a name that does not resolve and an HTTP 503 from the door, as each manager says them (apt
// warns and exits 0, dnf 4 and zypper fail), plus libcurl's other transport failures.
var networkUnreachable = []string{
	"failed to fetch",
	"could not resolve",
	"temporary failure resolving",
	"could not connect",
	"unable to connect",
	"failed to connect",
	"connection refused",
	"connection failed",
	"network is unreachable",
	"no route to host",
	"timed out",
	"timeout was reached",
	"cannot download repomd.xml",
	"failed to download metadata",
	"temporarily unaccessible",
}

func containsAny(s string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

const (
	maxSummaryBytes = 512
	summaryEllipsis = "…"
)

func sanitizeSummary(s string) string {
	return truncateSummary(redactSecrets(strings.TrimSpace(s)), maxSummaryBytes)
}

// redactSecrets is s without its channel tokens and activation keys.
func redactSecrets(s string) string {
	for _, prefix := range []string{"och2.", "OAI-", "ort_"} {
		for {
			idx := strings.Index(s, prefix)
			if idx < 0 {
				break
			}
			end := idx + len(prefix)
			for end < len(s) && s[end] > ' ' && s[end] != '"' && s[end] != '\'' {
				end++
			}
			s = s[:idx] + "[redacted]" + s[end:]
		}
	}
	return s
}

func truncateSummary(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	// If the visible prefix contains only non-error noise (such as apt Hit/Get lines) and a later
	// line starts with an error marker, start at that error line and mark the omitted lead.
	prefix := ""
	probe := maxBytes - len(summaryEllipsis)
	if probe > 0 {
		head := s[:runeFloor(s, probe)]
		if !containsFailureSignal(head) {
			if rest, ok := sliceFromFirstErrorLine(s); ok {
				prefix = summaryEllipsis + "\n"
				s = rest
			}
		}
	}
	budget := maxBytes - len(prefix)
	if len(s) <= budget {
		return prefix + s
	}
	limit := budget - len(summaryEllipsis)
	if limit <= 0 {
		return summaryEllipsis
	}
	end := runeFloor(s, limit)
	window := s[:end]
	if nl := strings.LastIndexByte(window, '\n'); nl >= end/2 {
		head := trimTrailingSummary(window[:nl])
		if head != "" && len(head)+1+len(summaryEllipsis) <= budget {
			return prefix + head + "\n" + summaryEllipsis
		}
	}
	if sp := strings.LastIndexAny(window, " \t\r\n"); sp >= end/2 {
		head := trimTrailingSummary(window[:sp])
		if head != "" && len(head)+1+len(summaryEllipsis) <= budget {
			return prefix + head + " " + summaryEllipsis
		}
	}
	head := trimTrailingSummary(window)
	return prefix + head + summaryEllipsis
}

func runeFloor(s string, n int) int {
	if n >= len(s) {
		return len(s)
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

func trimTrailingSummary(s string) string {
	s = strings.TrimRight(s, " \t\r\n")
	for strings.HasSuffix(s, summaryEllipsis) {
		s = strings.TrimRight(strings.TrimSuffix(s, summaryEllipsis), " \t\r\n")
	}
	return s
}

func isErrorLine(line string) bool {
	t := strings.TrimSpace(line)
	for _, p := range []string{"E:", "Error:", "error:", "ERROR:", "Fatal:", "FATAL:", "fatal:", "Problem:"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

func containsFailureSignal(s string) bool {
	if classifySwapError(s) != activation.SwitchErrPackageSwapFailed {
		return true
	}
	for _, line := range strings.Split(s, "\n") {
		if isErrorLine(line) {
			return true
		}
	}
	return false
}

func sliceFromFirstErrorLine(s string) (string, bool) {
	offset := 0
	for offset < len(s) {
		nl := strings.IndexByte(s[offset:], '\n')
		var line string
		if nl < 0 {
			line = s[offset:]
		} else {
			line = s[offset : offset+nl]
		}
		if isErrorLine(line) {
			return strings.TrimSpace(s[offset:]), true
		}
		if nl < 0 {
			break
		}
		offset += nl + 1
	}
	return "", false
}

func lookPathWithStandardDirs(file string) (string, error) {
	if p, err := exec.LookPath(file); err == nil {
		return p, nil
	}
	for _, dir := range []string{"/usr/local/sbin", "/usr/local/bin"} {
		candidate := filepath.Join(dir, file)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate, nil
		}
	}
	return "", exec.ErrNotFound
}

// checkPostgresSnapshotReady mirrors the package upgrade snapshot guard
// (packaging/nfpm/preinstall.sh and cmd/olivares/packageupgrade.go) before any
// package-manager swap runs. On PostgreSQL, the first start of olivares-business
// must capture a pre-migration pg_dump before applying commercial migrations;
// refusing here leaves Community installed, configured, and serving.
func checkPostgresSnapshotReady(cfg Config) error {
	var extraArgs string
	if cfg.EnvFilePath != "" {
		raw, err := readRegularNoFollow(cfg.EnvFilePath, 64<<10)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("read %s before package switch: %w", cfg.EnvFilePath, err)
			}
		} else {
			for _, line := range strings.Split(string(raw), "\n") {
				trimmed := strings.TrimLeft(strings.TrimSuffix(line, "\r"), " \t")
				val, ok := strings.CutPrefix(trimmed, "OLIVARES_EXTRA_ARGS=")
				if !ok {
					continue
				}
				if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
					val = val[1 : len(val)-1]
				}
				extraArgs = val
			}
		}
	}

	dataDir := cfg.DataDir
	var engine, dsn, adminDSN string
	allowPriv := false
	fields := strings.Fields(extraArgs)
	for i := 0; i < len(fields); i++ {
		arg := fields[i]
		nextVal := func() string {
			if i+1 < len(fields) {
				i++
				return fields[i]
			}
			return ""
		}
		switch {
		case strings.HasPrefix(arg, "--engine="):
			engine = strings.TrimPrefix(arg, "--engine=")
		case arg == "--engine":
			engine = nextVal()
		case strings.HasPrefix(arg, "--dsn="):
			dsn = strings.TrimPrefix(arg, "--dsn=")
		case arg == "--dsn":
			dsn = nextVal()
		case strings.HasPrefix(arg, "--admin-dsn="):
			adminDSN = strings.TrimPrefix(arg, "--admin-dsn=")
		case arg == "--admin-dsn":
			adminDSN = nextVal()
		case strings.HasPrefix(arg, "--data-dir="):
			dataDir = strings.TrimPrefix(arg, "--data-dir=")
		case arg == "--data-dir":
			if v := nextVal(); v != "" {
				dataDir = v
			}
		case arg == "--allow-privileged-db-role":
			allowPriv = true
		case strings.HasPrefix(arg, "--allow-privileged-db-role="):
			b, err := strconv.ParseBool(strings.TrimPrefix(arg, "--allow-privileged-db-role="))
			allowPriv = err == nil && b
		}
	}

	isPG := engine == "postgres"
	if dsn == "" && dataDir != "" {
		pgDir := filepath.Join(dataDir, "postgres")
		if info, err := os.Stat(pgDir); err == nil && info.IsDir() {
			isPG = true
			if adminDSN == "" {
				if fi, err := os.Stat(filepath.Join(pgDir, "admin.dsn")); err == nil && fi.Mode().IsRegular() {
					adminDSN = "saved"
				}
			}
		}
	}
	if !isPG {
		return nil
	}
	if adminDSN == "" && !allowPriv {
		return fmt.Errorf("this host stores its data in PostgreSQL without --admin-dsn, so switching to %s would refuse to start (it takes a pre-migration pg_dump snapshot first); add --admin-dsn=file:<path> to OLIVARES_EXTRA_ARGS in /etc/olivares/olivares.env, then retry (docs/UPGRADE-AND-ROLLBACK.md)", PaidPackage)
	}
	if _, err := cfg.LookPath("pg_dump"); err != nil {
		return fmt.Errorf("this host stores its data in PostgreSQL and pg_dump is not installed, so switching to %s would refuse to start (it takes a pre-migration pg_dump snapshot first); install the PostgreSQL client package, then retry (docs/UPGRADE-AND-ROLLBACK.md)", PaidPackage)
	}
	return nil
}
