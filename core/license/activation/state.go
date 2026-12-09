// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// File names under the engine data directory (`/var/lib/olivares`).
const (
	RefreshStateSchema    = "olivares.ai/activation-refresh/v2"
	RefreshStateFile      = "activation-refresh.json"
	ChannelCredentialFile = "channel-credential.tok"

	PublicSubdir             = "public"
	EditionSwitchRequestFile = "edition-switch.request"
	EditionSwitchStatusFile  = "edition-switch.status"
	LicenseChangedFile       = "license.changed"
)

// Activation lifecycle states recorded in activation-refresh.json.
const (
	StateActive  = "active"
	StateRefused = "refused"
)

// Edition switch phases (STAGE2-SPEC §5.3).
const (
	SwitchPhaseIdle               = "idle"
	SwitchPhaseChecking           = "checking"
	SwitchPhaseConfiguringChannel = "configuring_channel"
	SwitchPhaseInstalling         = "installing"
	SwitchPhaseRestarting         = "restarting"
	SwitchPhaseDone               = "done"
	SwitchPhaseFailed             = "failed"
)

// Edition switch closed error codes (STAGE2-SPEC §5.3).
const (
	SwitchErrLicenseMissingOrExpired     = "license_missing_or_expired"
	SwitchErrLicenseSymlink              = "license_symlink"
	SwitchErrLicenseUntrusted            = "license_untrusted"
	SwitchErrOriginInvalid               = "origin_invalid"
	SwitchErrUnsupportedPackageManager   = "unsupported_package_manager"
	SwitchErrNetworkUnreachable          = "network_unreachable"
	SwitchErrSignatureVerificationFailed = "signature_verification_failed"
	SwitchErrPackageSwapFailed           = "package_swap_failed"
	SwitchErrReadinessTimeout            = "readiness_timeout"
)

// RefreshState is persisted at `/var/lib/olivares/activation-refresh.json` (0600 olivares:olivares).
// By SP-4 invariant it NEVER stores the raw `OAI-...` activation key; it holds ONLY the
// server-scoped `refresh_token` (`ort_<64 hex>`) bound to `(instance_id, fingerprint)`.
type RefreshState struct {
	Schema       string    `json:"schema"`
	InstanceID   string    `json:"instance_id"`
	RefreshToken string    `json:"refresh_token"`
	RefreshAfter time.Time `json:"refresh_after"`
	Edition      string    `json:"edition"`
	State        string    `json:"state"`
	Reason       string    `json:"reason,omitempty"`
	Install      string    `json:"install,omitempty"`
	ActivatedAt  time.Time `json:"activated_at"`
	LastRefresh  time.Time `json:"last_refresh,omitzero"`
	LastError    string    `json:"last_error,omitempty"`
}

// EditionSwitchStatus is written atomically by the root switcher at
// `/var/lib/olivares/public/edition-switch.status` (0644) and read by `GET /v1/console/license`.
type EditionSwitchStatus struct {
	Phase     string    `json:"phase"`
	Edition   string    `json:"edition,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	ErrorCode string    `json:"error_code,omitempty"`
	Message   string    `json:"message,omitempty"`
}

// ReadRefreshState loads `<dataDir>/activation-refresh.json`. Returns (nil, false, nil) if absent.
func ReadRefreshState(dataDir string) (*RefreshState, bool, error) {
	if dataDir == "" {
		return nil, false, nil
	}
	b, err := os.ReadFile(filepath.Join(dataDir, RefreshStateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var st RefreshState
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, false, fmt.Errorf("parse %s: %w", RefreshStateFile, err)
	}
	if st.Schema != RefreshStateSchema || st.InstanceID == "" {
		return nil, false, fmt.Errorf("invalid %s schema or instance_id", RefreshStateFile)
	}
	return &st, true, nil
}

// WriteRefreshState atomically writes `<dataDir>/activation-refresh.json` with mode 0600.
// Refuses to write if the refresh token looks like a raw `OAI-` activation key (SP-4 guard).
func WriteRefreshState(dataDir string, st *RefreshState) error {
	if dataDir == "" {
		return errors.New("dataDir is required")
	}
	if strings.HasPrefix(strings.TrimSpace(st.RefreshToken), "OAI-") {
		return errors.New("refusing to persist raw OAI- activation key in activation-refresh.json")
	}
	cp := *st
	cp.Schema = RefreshStateSchema
	b, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return atomicWriteFile(filepath.Join(dataDir, RefreshStateFile), b, 0o600)
}

// WriteChannelCredential atomically writes `<dataDir>/channel-credential.tok` with mode 0600.
func WriteChannelCredential(dataDir, token string) error {
	if dataDir == "" {
		return errors.New("dataDir is required")
	}
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return errors.New("empty channel credential")
	}
	return atomicWriteFile(filepath.Join(dataDir, ChannelCredentialFile), []byte(trimmed+"\n"), 0o600)
}

// ReadChannelCredential reads `<dataDir>/channel-credential.tok`. Returns ("", false, nil) if absent.
func ReadChannelCredential(dataDir string) (string, bool, error) {
	if dataDir == "" {
		return "", false, nil
	}
	b, err := os.ReadFile(filepath.Join(dataDir, ChannelCredentialFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return strings.TrimSpace(string(b)), true, nil
}

// ReadEditionSwitchStatus reads `<dataDir>/public/edition-switch.status`. Returns nil if absent or unreadable.
func ReadEditionSwitchStatus(dataDir string) *EditionSwitchStatus {
	if dataDir == "" {
		return nil
	}
	dataRoot, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil
	}
	defer func() { _ = dataRoot.Close() }()
	info, err := dataRoot.Lstat(PublicSubdir)
	if err != nil || !info.IsDir() {
		return nil
	}
	pubRoot, err := dataRoot.OpenRoot(PublicSubdir)
	if err != nil {
		return nil
	}
	defer func() { _ = pubRoot.Close() }()
	fInfo, err := pubRoot.Lstat(EditionSwitchStatusFile)
	if err != nil || !fInfo.Mode().IsRegular() {
		return nil
	}
	f, err := pubRoot.Open(EditionSwitchStatusFile)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return nil
	}
	var st EditionSwitchStatus
	if err := json.Unmarshal(b, &st); err != nil || st.Phase == "" {
		return nil
	}
	return &st
}

// WriteEditionSwitchStatus atomically writes `<dataDir>/public/edition-switch.status` (mode 0644)
// via descriptor-pinned os.Root operations inside `<dataDir>/public/`.
//
// Per SP-7 / STAGE2-SPEC §5.2 #5: it NEVER creates `<dataDir>/public/` itself so SELinux
// `olivares_engine_public_t` labeling on the directory is always preserved.
// Descriptor pinning prevents root from following a symlink swapped into `<dataDir>/public`
// by an unprivileged `olivares` process (TOCTOU symlink hardening).
func WriteEditionSwitchStatus(dataDir string, st EditionSwitchStatus) error {
	if dataDir == "" {
		return errors.New("dataDir is required")
	}
	if st.UpdatedAt.IsZero() {
		st.UpdatedAt = time.Now().UTC()
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')

	dataRoot, err := os.OpenRoot(dataDir)
	if err != nil {
		return fmt.Errorf("open data directory %s: %w", dataDir, err)
	}
	defer func() { _ = dataRoot.Close() }()

	pubPath := filepath.Join(dataDir, PublicSubdir)
	info, err := dataRoot.Lstat(PublicSubdir)
	if err != nil {
		return fmt.Errorf("public directory %s must already exist: %w", pubPath, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("public path %s is not a directory", pubPath)
	}
	pubRoot, err := dataRoot.OpenRoot(PublicSubdir)
	if err != nil {
		return fmt.Errorf("open public directory %s: %w", pubPath, err)
	}
	defer func() { _ = pubRoot.Close() }()

	return atomicWriteInRoot(pubRoot, EditionSwitchStatusFile, b, 0o644)
}

// TouchEditionSwitchRequest rings `/var/lib/olivares/public/edition-switch.request` with an
// empty/timestamp doorbell (SP-1: root switcher ignores all bytes of this file).
func TouchEditionSwitchRequest(dataDir string, now time.Time) error {
	pubDir := filepath.Join(dataDir, PublicSubdir)
	if err := os.MkdirAll(pubDir, 0o755); err != nil {
		return err
	}
	return atomicWriteFile(filepath.Join(pubDir, EditionSwitchRequestFile), []byte(now.UTC().Format(time.RFC3339Nano)+"\n"), 0o644)
}

// TouchLicenseChanged rings `/var/lib/olivares/public/license.changed` so root path units
// (`olivares-edition-switch.path` or `olivares-entitled-repo.path`) sync or clean channel auth.
func TouchLicenseChanged(dataDir string, now time.Time) error {
	pubDir := filepath.Join(dataDir, PublicSubdir)
	if err := os.MkdirAll(pubDir, 0o755); err != nil {
		return err
	}
	return atomicWriteFile(filepath.Join(pubDir, LicenseChangedFile), []byte(now.UTC().Format(time.RFC3339Nano)+"\n"), 0o644)
}

func atomicWriteInRoot(root *os.Root, name string, data []byte, mode os.FileMode) error {
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tmpName := "." + name + ".tmp-" + hex.EncodeToString(rnd[:])
	tmp, err := root.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = root.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := root.Rename(tmpName, name); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func atomicWriteFile(dst string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(dst)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}
