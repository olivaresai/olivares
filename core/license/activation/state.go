// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"context"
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
	"sync"
	"time"
)

// File names under the engine data directory (`/var/lib/olivares`).
const (
	RefreshStateSchema    = "olivares.ai/activation-refresh/v2"
	RefreshStateFile      = "activation-refresh.json"
	ChannelCredentialFile = "channel-credential.tok"
	LicenseFile           = "license.key"
	// InstanceFingerprintFile holds the fallback server fingerprint on hosts without /etc/machine-id.
	InstanceFingerprintFile = "instance-fingerprint"
	// ActivationLockFile is the lock every writer of the three files above holds (Update).
	ActivationLockFile = "activation.lock"
	// RequestLockFile is the lock every writer of the three files above holds from before it asks
	// the license service until what the service answered is stored (Serialize).
	RequestLockFile = "activation.request.lock"

	PublicSubdir             = "public"
	EditionSwitchRequestFile = "edition-switch.request" // written by 1.0.2 to 1.0.5; nothing watches it now
	EditionSwitchStatusFile  = "edition-switch.status"
	LicenseChangedFile       = "license.changed"
)

// Activation lifecycle states recorded in activation-refresh.json.
const (
	StateActive  = "active"
	StateRefused = "refused"
)

// Edition switch phases.
const (
	SwitchPhaseIdle               = "idle"
	SwitchPhaseChecking           = "checking"
	SwitchPhaseConfiguringChannel = "configuring_channel"
	SwitchPhaseInstalling         = "installing"
	SwitchPhaseRestarting         = "restarting"
	SwitchPhaseDone               = "done"
	SwitchPhaseFailed             = "failed"
)

// Edition switch closed error codes.
const (
	SwitchErrLicenseMissingOrExpired = "license_missing_or_expired"
	// SwitchErrLicenseNotYetValid: the license starts after this server's clock (a clock behind the
	// license service's). It is not missing nor expired: the entitled channel is kept.
	SwitchErrLicenseNotYetValid = "license_not_yet_valid"
	// SwitchErrChannelCredentialInvalid: the license is valid, but the package channel credential
	// beside it is missing, has ended or does not match it. The entitled channel is kept.
	SwitchErrChannelCredentialInvalid = "channel_credential_invalid"
	// SwitchErrActivationLocked: the key activation's lock could not be taken (a writer held it past
	// its wait, or something other than a regular file sits at its path), so the license and its
	// credential were not read. Nothing is concluded from it: the entitled channel is kept.
	SwitchErrActivationLocked            = "activation_locked"
	SwitchErrLicenseSymlink              = "license_symlink"
	SwitchErrLicenseUntrusted            = "license_untrusted"
	SwitchErrOriginInvalid               = "origin_invalid"
	SwitchErrUnsupportedPackageManager   = "unsupported_package_manager"
	SwitchErrNetworkUnreachable          = "network_unreachable"
	SwitchErrSignatureVerificationFailed = "signature_verification_failed"
	SwitchErrPackageSwapFailed           = "package_swap_failed"
	SwitchErrReadinessTimeout            = "readiness_timeout"
	// SwitchErrPaidPackageOlder: the newest paid package the entitled channel offers is older than the Olivares AI
	// Community package this server runs, or, on Olivares AI Server, the channel offers none yet. The switch refused
	// before any package changed; it completes once the paid release of the same version is published (edition-switch,
	// Settings, or the next license renewal).
	SwitchErrPaidPackageOlder = "paid_package_older_than_engine"
	// SwitchErrPackageManagerBusy: another package operation held the package manager's lock (apt's dpkg lock, the
	// RPM transaction lock, zypper's system management lock). Nothing was changed; the switch completes once it ends.
	SwitchErrPackageManagerBusy = "package_manager_busy"
)

// RefreshState is persisted at `/var/lib/olivares/activation-refresh.json` (0600 olivares:olivares).
// It NEVER stores the raw `OAI-...` activation key; it holds ONLY the
// server-scoped `refresh_token` (`ort_<64 hex>`) bound to `(instance_id, fingerprint)`.
type RefreshState struct {
	Schema       string    `json:"schema"`
	InstanceID   string    `json:"instance_id"`
	RefreshToken string    `json:"refresh_token"`
	RefreshAfter time.Time `json:"refresh_after"`
	Edition      string    `json:"edition"`
	State        string    `json:"state"`
	Reason       string    `json:"reason,omitempty"`
	// Server is the server the activation was made on, as ServerID names it ("" until the first
	// renewal of an activation that Olivares AI 1.0.5 or earlier stored). The license service renews
	// the activation for that server only, and several servers of one deployment may keep this file.
	Server      string    `json:"server,omitempty"`
	Install     string    `json:"install,omitempty"`
	ActivatedAt time.Time `json:"activated_at"`
	LastRefresh time.Time `json:"last_refresh,omitzero"`
	LastError   string    `json:"last_error,omitempty"`
	// LastErrorDetail says in a sentence what the last renewal that did not complete met (what the
	// service or what answered for it said); the license stays in place.
	LastErrorDetail string `json:"last_error_detail,omitempty"`
	// PaidThrough is the end of the paid term as the license service last reported it (zero: not
	// reported). The license in license.key ends with its lease, never with the term.
	PaidThrough time.Time `json:"paid_through,omitzero"`
	// Held are renewals the license service signed that start after this server's clock (a clock
	// behind the service's), oldest start first. Each is installed when this clock reaches its
	// start; the license in place keeps running until then. A held renewal carries only what it
	// installs: never a refresh token or an instance, which are the state's alone.
	Held []HeldRenewal `json:"held,omitempty"`
}

// HeldRenewal is a license the license service signed for this server that starts after this
// server's clock.
type HeldRenewal struct {
	// License is the signed license; it starts at ValidFrom by this server's clock.
	License   string    `json:"license"`
	ValidFrom time.Time `json:"valid_from"`
	// ChannelCredential is the package channel credential that came with it, if it was not
	// written at once (it names another edition than the license in place).
	ChannelCredential string `json:"channel_credential,omitempty"`
	// ReceivedAt is this server's clock when the service's answer was read: with the license's
	// issued_at (the service's clock then) it tells the service's clock at any later moment.
	ReceivedAt time.Time `json:"received_at"`
}

// EditionSwitchStatus is written atomically by the root switcher (on Olivares AI Server, by its edition step) at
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

// WriteRefreshState replaces `<dataDir>/activation-refresh.json` with st, under the activation's
// lock. It reads nothing first: it is for fixtures and tests. Every writer in the product goes
// through Update, which reads the state under the same lock it writes it.
func WriteRefreshState(dataDir string, st *RefreshState) error {
	return Update(dataDir, func(tx *Tx) error { return tx.WriteState(st) })
}

// Tx is one Update: the activation's state as read under the lock, and the writes of its files.
// Each write is atomic (a new file renamed over the old one, flushed with its directory) and keeps
// the file's mode and owner; the writes happen in the order they are called.
type Tx struct {
	dir string
	// State is activation-refresh.json as read under the lock: nil when there is none, or when it
	// could not be read (ReadErr).
	State   *RefreshState
	ReadErr error
}

// Update is the one way the product writes a key activation's files (activation-refresh.json,
// license.key, channel-credential.tok): it takes the activation's lock in dataDir, which the
// engine, `olivares activate` and `olivares deactivate` share across processes, reads the state,
// and lets change write what it decides from what it read. A writer that decided on a state it read
// earlier (before a request to the license service) compares it with tx.State before it writes:
// another writer may have stored a newer refresh token meanwhile.
func Update(dataDir string, change func(tx *Tx) error) error {
	if dataDir == "" {
		return errors.New("dataDir is required")
	}
	unlock, err := lockActivation(dataDir, true, true)
	if err != nil {
		return err
	}
	defer unlock()
	st, ok, rerr := ReadRefreshState(dataDir)
	if !ok {
		st = nil
	}
	return change(&Tx{dir: dataDir, State: st, ReadErr: rerr})
}

// RequestWait bounds how long a writer waits for the request lock: its holder asks the license
// service once (30 s at most) and stores the answer (Update waits 30 s at most).
var RequestWait = 2 * time.Minute

// ErrActivationInProgress: another activation, renewal or license change of this data directory
// held the request lock for longer than RequestWait. Nothing was sent.
var ErrActivationInProgress = errors.New("another activation or renewal of this server's license is in progress")

// Serialize holds the key activation's request lock of dataDir until release is called: every
// writer of a key activation's files (activation-refresh.json, license.key,
// channel-credential.tok) takes it before it asks the license service (or, when it asks nothing,
// before it writes), and releases it once what it decided is stored. The license service rotates
// an activation's refresh token when it answers, so two requests that overlap could be answered in
// one order and stored in the other, leaving the server with a token the service has retired; under
// this lock the service sees the requests in the order this server stores their answers.
//
// It is a flock on its own file (never activation.lock, which the engine and the root switcher
// take for a few milliseconds and must not wait behind a request), created 0644 by the first
// writer, across processes, containers that share the data directory and engines started on the
// same one. The kernel drops it when its holder dies, so a crash never leaves it held. waiting,
// when set, runs once if another holder makes this one wait; the wait ends with ctx or after
// RequestWait (ErrActivationInProgress), and then nothing was sent.
func Serialize(ctx context.Context, dataDir string, waiting func()) (release func(), err error) {
	if dataDir == "" {
		return nil, errors.New("dataDir is required")
	}
	unlock, err := serialize(ctx, dataDir, waiting)
	if err != nil {
		return nil, err
	}
	var once sync.Once
	return func() { once.Do(unlock) }, nil
}

// ReadLocked runs read holding the activation's lock shared, so that what it reads of the three
// files is what one writer left; it never creates the lock file (the root edition switcher).
func ReadLocked(dataDir string, read func() error) error {
	unlock, err := lockActivation(dataDir, false, false)
	if err != nil {
		return err
	}
	defer unlock()
	return read()
}

// afterWrite, set only by tests, runs after each write of a key activation's file: the tests that
// stop the process at each write prove which file is written first.
var afterWrite func(name string)

func wrote(name string, err error) error {
	if err == nil && afterWrite != nil {
		afterWrite(name)
	}
	return err
}

// WriteState replaces activation-refresh.json with st.
func (tx *Tx) WriteState(st *RefreshState) error {
	if err := wrote(RefreshStateFile, writeRefreshState(tx.dir, st)); err != nil {
		return err
	}
	cp := *st
	cp.Schema = RefreshStateSchema
	tx.State = &cp
	return nil
}

// RemoveState removes activation-refresh.json.
func (tx *Tx) RemoveState() error {
	tx.State = nil
	return wrote(RefreshStateFile, removeIfPresent(filepath.Join(tx.dir, RefreshStateFile)))
}

// License is license.key's content, trimmed ("" when there is none).
func (tx *Tx) License() string {
	raw, err := os.ReadFile(filepath.Join(tx.dir, LicenseFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// WriteLicense replaces license.key with blob.
func (tx *Tx) WriteLicense(blob string) error {
	return wrote(LicenseFile, atomicWriteFile(filepath.Join(tx.dir, LicenseFile), []byte(strings.TrimSpace(blob)+"\n"), 0o600))
}

// RemoveLicense removes license.key.
func (tx *Tx) RemoveLicense() error {
	return wrote(LicenseFile, removeIfPresent(filepath.Join(tx.dir, LicenseFile)))
}

// WriteChannelCredential replaces channel-credential.tok with token.
func (tx *Tx) WriteChannelCredential(token string) error {
	return wrote(ChannelCredentialFile, writeChannelCredential(tx.dir, token))
}

// RemoveChannelCredential removes channel-credential.tok.
func (tx *Tx) RemoveChannelCredential() error {
	return wrote(ChannelCredentialFile, removeIfPresent(filepath.Join(tx.dir, ChannelCredentialFile)))
}

func removeIfPresent(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// writeRefreshState atomically writes `<dataDir>/activation-refresh.json` with mode 0600.
// Refuses to write if the refresh token looks like a raw `OAI-` activation key.
func writeRefreshState(dataDir string, st *RefreshState) error {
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

// writeChannelCredential atomically writes `<dataDir>/channel-credential.tok` with mode 0600.
func writeChannelCredential(dataDir, token string) error {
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
// It NEVER creates `<dataDir>/public/` itself so SELinux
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

// TouchLicenseChanged rings `/var/lib/olivares/public/license.changed` so root path units
// (`olivares-edition-switch.path` or `olivares-entitled-repo.path`) sync or clean channel auth.
// Uses mode 0600 (matching notifyLicenseChanged) so alternating CLI and engine rings never need
// fchmod and therefore never emit IN_ATTRIB on the parent directory.
func TouchLicenseChanged(dataDir string, now time.Time) error {
	pubDir := filepath.Join(dataDir, PublicSubdir)
	if err := os.MkdirAll(pubDir, 0o755); err != nil {
		return err
	}
	return ringDoorbell(filepath.Join(pubDir, LicenseChangedFile), []byte(now.UTC().Format(time.RFC3339Nano)+"\n"), 0o600)
}

// ringDoorbell rewrites an existing doorbell in place (RingInPlace says why) and creates it
// atomically when it is absent or is not a file it may write through.
func ringDoorbell(path string, data []byte, mode os.FileMode) error {
	if RingInPlace(path, data, mode) {
		return nil
	}
	return atomicWriteFile(path, data, mode)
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
	if err := keepOwner(tmp, dst); err != nil {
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
	return syncDir(dir)
}
