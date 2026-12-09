// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package editionswitch implements the zero-secret root edition switcher (`olivares edition-switch`)
// per STAGE2-SPEC §5.2 and security properties SP-1, SP-2, SP-3, SP-7, B5, #S2-F1, and Builder Note #3.
package editionswitch

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

// Fixed package and system paths (SP-2, SP-3).
const (
	PaidPackage            = "olivares-business"
	CommunityPackage       = "olivares"
	DefaultLockPath        = "/run/olivares-edition-switch.lock"
	DefaultEtcTrustPath    = "/etc/olivares/license-trust.json"
	DefaultServiceEnvPath  = "/etc/olivares/license-service.env"
	DefaultDataDir         = "/var/lib/olivares"
	DefaultReadinessBudget = 15 * time.Minute
)

// ErrSymlink is returned when a required credential or trust file is a symbolic link (SP-2).
var ErrSymlink = errors.New("symbolic link refused")

// ErrPermission is returned when edition-switch is invoked without root privileges.
var ErrPermission = errors.New("root privileges required")

// Result describes the completed outcome of one switcher run.
type Result struct {
	Status  activation.EditionSwitchStatus
	Skipped bool // true if lock was already held
}

// Config holds injectable dependencies so every security invariant (SP-1..SP-3, B5, Builder Note #3)
// is unit-testable without real root or OS package managers.
type Config struct {
	DataDir            string
	RootFS             string // "/" in production; temp dir in tests
	LockPath           string
	EtcTrustPath       string
	ServiceEnvPath     string
	EnforceRootOwner   bool
	EUID               func() int
	Now                func() time.Time
	EmbeddedKeys       func() []ed25519.PublicKey
	DetectManager      func() string
	IsPaidInstalled    func(ctx context.Context, manager string) (bool, error)
	Exec               func(ctx context.Context, name string, args ...string) (stderr string, err error)
	WaitReady          func(ctx context.Context, dataDir string) error
	AllowMissingPublic bool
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
	if out.EUID == nil {
		out.EUID = os.Geteuid
	}
	if out.Now == nil {
		out.Now = time.Now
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

// Run executes one root edition-switch pass strictly following STAGE2-SPEC §5.2 steps 1-9.
// It NEVER reads `<DataDir>/public/edition-switch.request` (SP-1), NEVER reads
// `<DataDir>/license-trust.json` (SP-2), and NEVER creates `<DataDir>/public` (SP-7).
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

	now := cfg.Now().UTC()

	// Confirm /var/lib/olivares/public already exists and is a real directory, not a symlink (SP-7: root NEVER creates it).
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
	// strictly against compiled-in release key + optional root-owned /etc/olivares/license-trust.json (SP-2).
	keys, hasEtcTrust, err := loadStrictTrustKeys(cfg)
	if err != nil {
		cleanupChannelFiles(cfg.RootFS, manager)
		st := activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseFailed,
			ErrorCode: activation.SwitchErrLicenseUntrusted,
			Message:   sanitizeSummary(err.Error()),
		}
		writeStatus(st)
		return Result{Status: st}, err
	}

	verified, errCode, verifyErr := verifyLocalCredentials(cfg.DataDir, keys, now)
	if verifyErr != nil {
		// Builder Note #3 & #S2-F1: Whether already on olivares-business OR still on Community,
		// always remove any leftover entitled repo & credential files when license/token is
		// absent, expired, or invalid, and NEVER uninstall olivares-business!
		cleanupChannelFiles(cfg.RootFS, manager)
		if paidInstalled && (errCode == activation.SwitchErrLicenseMissingOrExpired) {
			st := activation.EditionSwitchStatus{
				Phase:   activation.SwitchPhaseIdle,
				Message: "License absent or expired; entitled package channel removed while keeping olivares-business installed.",
			}
			writeStatus(st)
			return Result{Status: st}, nil
		}
		st := activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseFailed,
			ErrorCode: errCode,
			Message:   sanitizeSummary(verifyErr.Error()),
		}
		writeStatus(st)
		return Result{Status: st}, verifyErr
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
		writeStatus(st)
		return Result{Status: st}, err
	}

	if manager == "" {
		st := activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseFailed,
			Edition:   verified.edition,
			ErrorCode: activation.SwitchErrUnsupportedPackageManager,
			Message:   "No supported package manager (apt, dnf, zypper) detected.",
		}
		writeStatus(st)
		return Result{Status: st}, errors.New(st.Message)
	}

	// Step 4 (#S2-F1): Already on olivares-business -> sync root-only channel auth and exit 0.
	if paidInstalled {
		if err := writeChannel(cfg.RootFS, manager, origin, verified.channelToken, hasEtcTrust); err != nil {
			st := activation.EditionSwitchStatus{
				Phase:     activation.SwitchPhaseFailed,
				Edition:   verified.edition,
				ErrorCode: activation.SwitchErrPackageSwapFailed,
				Message:   sanitizeSummary(err.Error()),
			}
			writeStatus(st)
			return Result{Status: st}, err
		}
		st := activation.EditionSwitchStatus{
			Phase:   activation.SwitchPhaseDone,
			Edition: verified.edition,
			Message: "Licensed package active; package channel credential synced.",
		}
		writeStatus(st)
		return Result{Status: st}, nil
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
		writeStatus(st)
		return Result{Status: st}, err
	}

	// Step 8: Swap Community package -> hardcoded `olivares-business` via direct execve (SP-3, B5).
	writeStatus(activation.EditionSwitchStatus{
		Phase:   activation.SwitchPhaseInstalling,
		Edition: verified.edition,
		Message: "Installing olivares-business from the signed package channel.",
	})
	if errCode, err := runPackageSwap(ctx, cfg, manager); err != nil {
		st := activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseFailed,
			Edition:   verified.edition,
			ErrorCode: errCode,
			Message:   sanitizeSummary(err.Error()),
		}
		writeStatus(st)
		return Result{Status: st}, err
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
			writeStatus(st)
			return Result{Status: st}, err
		}
	}

	st := activation.EditionSwitchStatus{
		Phase:   activation.SwitchPhaseDone,
		Edition: verified.edition,
		Message: "Licensed package active on this server.",
	}
	writeStatus(st)
	return Result{Status: st}, nil
}

type verifiedCreds struct {
	edition      string
	channelToken string
	instanceID   string
	exp          time.Time
}

// VerifiedChannel is the cryptographically verified Stage 2 package channel material read from DataDir.
// Shared by both `olivares edition-switch` and `olivares-entitled-repo` (B3) so both enforce the exact
// same SP-2 trust rules (O_NOFOLLOW, compiled-in release key, root-owned /etc/olivares/ overrides only).
type VerifiedChannel struct {
	Edition      string
	Origin       string
	ChannelToken string
	InstanceID   string
	ExpiresAt    time.Time
}

// HasV2ActivationState reports whether DataDir holds Stage 2 activation state (`activation-refresh.json`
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

// VerifyV2Channel validates license.key, channel-credential.tok, and the trusted origin per SP-2.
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
	// SP-2: Optional sandbox trust ONLY from root-owned non-symlink /etc/olivares/license-trust.json.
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

func verifyLocalCredentials(dataDir string, keys []ed25519.PublicKey, now time.Time) (verifiedCreds, string, error) {
	licPath := filepath.Join(dataDir, "license.key")
	tokPath := filepath.Join(dataDir, activation.ChannelCredentialFile)

	licBytes, err := readRegularNoFollow(licPath, license.MaxLicenseBlobBytes)
	if err != nil {
		if errors.Is(err, ErrSymlink) {
			return verifiedCreds{}, activation.SwitchErrLicenseSymlink, fmt.Errorf("license.key is a symbolic link")
		}
		return verifiedCreds{}, activation.SwitchErrLicenseMissingOrExpired, fmt.Errorf("read license.key: %w", err)
	}
	tokBytes, err := readRegularNoFollow(tokPath, 4096)
	if err != nil {
		if errors.Is(err, ErrSymlink) {
			return verifiedCreds{}, activation.SwitchErrLicenseSymlink, fmt.Errorf("channel-credential.tok is a symbolic link")
		}
		return verifiedCreds{}, activation.SwitchErrLicenseMissingOrExpired, fmt.Errorf("read channel-credential.tok: %w", err)
	}

	blob := strings.TrimSpace(string(licBytes))
	token := strings.TrimSpace(string(tokBytes))
	if blob == "" || token == "" {
		return verifiedCreds{}, activation.SwitchErrLicenseMissingOrExpired, errors.New("license or channel credential is empty")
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
		return verifiedCreds{}, activation.SwitchErrLicenseMissingOrExpired, fmt.Errorf("license is not currently valid (%s)", st)
	}
	edition := strings.ToLower(strings.TrimSpace(verified.Edition(st)))
	if edition != license.EditionEngineer && edition != license.EditionBusiness && edition != license.EditionEnterprise {
		return verifiedCreds{}, activation.SwitchErrLicenseMissingOrExpired, fmt.Errorf("license grants no paid edition (%q)", edition)
	}

	// Verify compact och2 channel token against strict compiled-in/root keyring.
	chClaims, err := activation.VerifyChannelToken(token, keys, now)
	if err != nil {
		if errors.Is(err, activation.ErrChannelTokenUntrusted) {
			return verifiedCreds{}, activation.SwitchErrLicenseUntrusted, fmt.Errorf("channel-credential.tok signature untrusted: %w", err)
		}
		return verifiedCreds{}, activation.SwitchErrLicenseMissingOrExpired, fmt.Errorf("channel-credential.tok invalid or expired: %w", err)
	}

	// Cross-bind channel token to license.key deployment_id and paid edition.
	if verified.IsCredentialV3() && verified.Credential.Deployment != "" && chClaims.Subject != verified.Credential.Deployment {
		return verifiedCreds{}, activation.SwitchErrLicenseUntrusted, errors.New("channel token subject does not match license deployment_id")
	}
	if !activation.SetMatchesEdition(chClaims.Set, edition) {
		return verifiedCreds{}, activation.SwitchErrLicenseUntrusted, fmt.Errorf("channel token set %q does not match license edition %q", chClaims.Set, edition)
	}
	if !(activation.PackageCredential{Username: "license", Password: token}).Valid() {
		return verifiedCreds{}, activation.SwitchErrLicenseMissingOrExpired, errors.New("channel token fails PackageCredential validation")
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
		host := u.Hostname()
		if !allowLoopbackHTTP || (host != "127.0.0.1" && host != "localhost" && host != "::1") {
			return "", fmt.Errorf("non-https license service origin %q refused", origin)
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

func cleanupChannelFiles(rootFS, manager string) {
	if manager == "" {
		return
	}
	for _, p := range entitledrepo.ChannelPaths(manager) {
		_ = os.Remove(filepath.Join(rootFS, strings.TrimPrefix(p, "/")))
	}
}

func runPackageSwap(ctx context.Context, cfg Config, manager string) (string, error) {
	if cfg.Exec == nil {
		return activation.SwitchErrPackageSwapFailed, errors.New("no package manager executor configured")
	}
	// SP-3 & B5: direct execve with exact fixed args (zero shell).
	switch manager {
	case entitledrepo.ManagerAPT:
		// B5: -o APT::Get::List-Cleanup=0 is mandatory so scoped update never wipes OS APT lists!
		if stderr, err := cfg.Exec(ctx, "apt-get", "update",
			"-o", "Dir::Etc::sourcelist="+entitledrepo.APTSources,
			"-o", "Dir::Etc::sourceparts=-",
			"-o", "APT::Get::List-Cleanup=0",
		); err != nil {
			return classifySwapError(stderr), fmt.Errorf("apt-get update failed: %w (%s)", err, sanitizeSummary(stderr))
		}
		if stderr, err := cfg.Exec(ctx, "apt-get", "install", "-y",
			"-o", "Dpkg::Options::=--force-confold",
			PaidPackage,
		); err != nil {
			return classifySwapError(stderr), fmt.Errorf("apt-get install failed: %w (%s)", err, sanitizeSummary(stderr))
		}
		return "", nil
	case entitledrepo.ManagerDNF:
		if stderr, err := cfg.Exec(ctx, "dnf", "swap", "-y", "--refresh", CommunityPackage, PaidPackage); err != nil {
			return classifySwapError(stderr), fmt.Errorf("dnf swap failed: %w (%s)", err, sanitizeSummary(stderr))
		}
		return "", nil
	case entitledrepo.ManagerZypper:
		repoArgs := append([]string{"--non-interactive", "--gpg-auto-import-keys", "refresh"}, entitledrepo.RepositoryIDs()...)
		if stderr, err := cfg.Exec(ctx, "zypper", repoArgs...); err != nil {
			return classifySwapError(stderr), fmt.Errorf("zypper refresh failed: %w (%s)", err, sanitizeSummary(stderr))
		}
		if stderr, err := cfg.Exec(ctx, "zypper", "--non-interactive", "install", "--force-resolution", PaidPackage); err != nil {
			return classifySwapError(stderr), fmt.Errorf("zypper install failed: %w (%s)", err, sanitizeSummary(stderr))
		}
		return "", nil
	default:
		return activation.SwitchErrUnsupportedPackageManager, fmt.Errorf("unsupported package manager %q", manager)
	}
}

func classifySwapError(stderr string) string {
	lower := strings.ToLower(stderr)
	switch {
	case strings.Contains(lower, "gpg") || strings.Contains(lower, "signature") || strings.Contains(lower, "no_pubkey"):
		return activation.SwitchErrSignatureVerificationFailed
	case strings.Contains(lower, "could not resolve") || strings.Contains(lower, "failed to fetch") ||
		strings.Contains(lower, "connection refused") || strings.Contains(lower, "timed out"):
		return activation.SwitchErrNetworkUnreachable
	default:
		return activation.SwitchErrPackageSwapFailed
	}
}

func sanitizeSummary(s string) string {
	s = strings.TrimSpace(s)
	// Never leak channel tokens or activation keys in status messages.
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
	if len(s) > 512 {
		return s[:512]
	}
	return s
}
