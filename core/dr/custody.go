// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/secure"
)

// Sealer file names and overrides are shared by boot, backup and restore.
const (
	SecretStoreKeyFile    = "secret-store.key"
	SecretStoreKeyEnv     = "OLIVARES_SECRET_STORE_KEY"
	TOTPSeedKeyFile       = "totp-seed.key"
	TOTPSeedKeyEnv        = "OLIVARES_TOTP_SEED_KEY"
	SSOSecretKeyFile      = "sso-secret.key"
	SSOSecretKeyEnv       = "OLIVARES_SSO_SECRET_KEY"
	EventingSecretKeyFile = "eventing-secret.key"
	EventingSecretKeyEnv  = "OLIVARES_EVENTING_SECRET_KEY"
)

// SecretStoreNextKeyFile holds the key `olivares keys rotate-store` seals the
// stored secrets under before it becomes SecretStoreKeyFile. It is in the data dir
// only while a rotation runs, or after one was interrupted. The name ends in ".key"
// so every rule that treats a *.key file as key material covers it.
const SecretStoreNextKeyFile = "secret-store-next.key"

// TOTPSeedNextKeyFile holds the key `olivares keys rotate-totp` seals the authenticator app
// enrollments under before it becomes TOTPSeedKeyFile. The next start settles an interrupted one.
const TOTPSeedNextKeyFile = "totp-seed-next.key"

// ErrStoreKeyRotationInterrupted means the data dir holds SecretStoreNextKeyFile:
// until `olivares keys rotate-store` finishes or abandons that rotation, which of
// the two keys opens the stored secrets is not known from the files.
var ErrStoreKeyRotationInterrupted = errors.New("a rotation of the secret store's key was interrupted")

// ErasureReplayMarker is the data-dir file a restore leaves before it replaces the
// store. The restore, or else the next serve boot before it opens the service,
// applies the erasure tombstones again and removes it (docs/DR-RUNBOOK.md).
const ErasureReplayMarker = "erasure-replay.pending"

// MarkErasureReplay leaves ErasureReplayMarker in dataDir, on the disk before it returns: a
// power cut after the store is replaced must not leave erased data back with nothing that says
// the erasures are still to be applied.
func MarkErasureReplay(dataDir string) error { return leaveMarker(dataDir, ErasureReplayMarker) }

// RestoredSessionsMarker is the data-dir file a restore leaves beside ErasureReplayMarker:
// the next serving start stops the sessions the restore brought back instead of resuming
// them by itself (they come back stopped, and their owners resume them), and removes it.
const RestoredSessionsMarker = "restored-sessions.pending"

// MarkRestoredSessions leaves RestoredSessionsMarker in dataDir, on the disk before it returns.
func MarkRestoredSessions(dataDir string) error { return leaveMarker(dataDir, RestoredSessionsMarker) }

// leaveMarker makes the empty file name in dataDir and flushes the directory that names it.
func leaveMarker(dataDir, name string) error {
	f, err := openMarker(dataDir, name)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return secure.SyncDir(dataDir)
}

// openMarker opens the marker name of dataDir, empty, to write it. The data directory belongs to the engine's
// account and the restore may run as root, so a link under that name is refused, never followed.
func openMarker(dataDir, name string) (*os.File, error) {
	path := filepath.Join(dataDir, name)
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file; remove it and run the restore again", path)
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|openNoFollow, 0o600)
}

// RestoreInProgressMarker is the data-dir file a CLI `olivares dr restore` writes before
// its first write to the target data directory and removes only after the store, keys,
// data subtrees and license are all in place and verified. If the restore process is
// killed (for example SIGKILL or power loss) mid-way, this marker stays behind so
// `olivares serve` and `olivares dr backup` refuse to start on or back up a half-written
// data directory.
const RestoreInProgressMarker = "dr-restore.in-progress"

// MarkRestoreInProgress writes RestoreInProgressMarker in dataDir (creating dataDir if absent)
// with detail, the bundle's name, and makes the file and its name durable before the restore
// changes anything.
func MarkRestoreInProgress(dataDir, detail string) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("write %s, which marks a restore in progress: %w", RestoreInProgressMarker, err)
		}
	}()
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	f, err := openMarker(dataDir, RestoreInProgressMarker)
	if err != nil {
		return err
	}
	_, err = f.WriteString(strings.TrimSpace(detail) + "\n")
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	// The name itself, where the system can sync a folder.
	if dir, err := os.Open(dataDir); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

// ClearRestoreInProgress removes RestoreInProgressMarker from dataDir once a restore has
// completed cleanly (or rolled back cleanly to the pre-restore state). What the restore wrote is
// put on the disks first: a power cut must not keep the removal and lose the keys or files.
func ClearRestoreInProgress(dataDir string) error {
	flushDisks()
	err := os.Remove(filepath.Join(dataDir, RestoreInProgressMarker))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// CheckRestoreInProgress refuses a data directory that holds RestoreInProgressMarker,
// meaning a previous `olivares dr restore` was interrupted before finishing.
func CheckRestoreInProgress(dataDir string) error {
	if strings.TrimSpace(dataDir) == "" {
		return nil
	}
	path := filepath.Join(dataDir, RestoreInProgressMarker)
	_, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check %s in %s: %w", RestoreInProgressMarker, dataDir, err)
	}
	return fmt.Errorf("data directory %s holds an incomplete restore (%s): an earlier 'olivares dr restore' stopped before finishing, so the store, keys or data subtrees may be half-written; run 'olivares dr restore --force' (or restore into a clean data directory) until it completes before starting the server", dataDir, RestoreInProgressMarker)
}

// SealerKeyFiles identifies the data-directory sealers and their environment overrides.
var SealerKeyFiles = []struct{ Name, Env string }{
	{SecretStoreKeyFile, SecretStoreKeyEnv},
	{TOTPSeedKeyFile, TOTPSeedKeyEnv},
	{SSOSecretKeyFile, SSOSecretKeyEnv},
	{EventingSecretKeyFile, EventingSecretKeyEnv},
}

// LostKeyMarkerExt ends the name of the file a start leaves beside a sealer key file that is
// missing while the store keeps values sealed under it, or may: it could not count them.
const LostKeyMarkerExt = ".lost"

// SealerKeysNotCarried names the sealer keys a backup of dataDir does not carry although what
// they sealed may need them: the ones left names (they hold no whole key, or the engine that
// serves dataDir misses them) and the missing ones a start recorded as lost (LostKeyMarkerExt).
// An earlier bundle may then be the only copy of such a key, so no retention deletes one after
// that backup. A key that is whole on the disk is not lost, whatever the bundle carries, and one
// its variable supplies is not either: the engine does not read the file.
func SealerKeysNotCarried(dataDir string, left []NotIncluded, getenv func(string) string) []string {
	var names []string
	for _, k := range SealerKeyFiles {
		if strings.TrimSpace(getenv(k.Env)) != "" {
			continue
		}
		if key, _, _ := SealerKeyInEffect(dataDir, k.Name, k.Env, getenv); key != nil {
			clear(key)
			continue
		}
		path := filepath.Join(dataDir, k.Name)
		_, err := os.Lstat(path)
		_, markErr := os.Lstat(path + LostKeyMarkerExt)
		if slices.ContainsFunc(left, func(n NotIncluded) bool { return n.Kind == TreeKindData && n.Name == k.Name }) ||
			errors.Is(err, fs.ErrNotExist) && markErr == nil {
			names = append(names, k.Name)
		}
	}
	return names
}

func decodeSealerKey(path string, b []byte) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(key) != 32 {
		clear(key)
		return nil, fmt.Errorf("%q is not a valid sealer key file", path)
	}
	return key, nil
}

// SealerKeyInEffect is the key serve seals and opens with for a sealer: its
// variable when set, otherwise the file in dir; from names which. It mints
// nothing, so a nil key with no error means there is none yet. While the data dir
// holds SecretStoreNextKeyFile no key of the secret store is in effect: the answer
// is ErrStoreKeyRotationInterrupted and from names that file, so a backup taken
// then vouches for no store key and a restore names it.
func SealerKeyInEffect(dir, name, env string, getenv func(string) string) (key []byte, from string, err error) {
	if name == SecretStoreKeyFile {
		next := filepath.Join(dir, SecretStoreNextKeyFile)
		if _, lerr := os.Lstat(next); lerr == nil {
			return nil, next, ErrStoreKeyRotationInterrupted
		}
	}
	if v := strings.TrimSpace(getenv(env)); v != "" {
		key, err = decodeSealerKey(env, []byte(v))
		return key, env, err
	}
	from = filepath.Join(dir, name)
	b, err := os.ReadFile(from)
	if os.IsNotExist(err) {
		return nil, from, nil
	}
	if err == nil {
		key, err = decodeSealerKey(from, b)
	}
	clear(b)
	return key, from, err
}

// SealerKeyProbe is HMAC-SHA-256 under a sealer key over the key's file name: it
// matches under that key only and carries no key material.
func SealerKeyProbe(key []byte, name string) string {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("olivares.dr.sealer.probe|" + name))
	return hex.EncodeToString(mac.Sum(nil))
}

// SameInstallation reports whether dataDir, before the restore writes to it,
// holds the bundle's audit signing keys. It is then the source's own data dir and
// the sealer key files it keeps are the source's. An older bundle has no sealer
// probe, so this is the only evidence it offers. ponytail: a sealer key file
// replaced on the source after that backup is not detected (the source cannot
// open those values either); a bundle with probes has no such gap.
func SameInstallation(dataDir string, m *Manifest) bool {
	matched := false
	for _, kr := range m.Keys {
		if kr.Role != RoleAudit || kr.PubSHA256 == "" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dataDir, kr.Name))
		if err != nil {
			return false
		}
		fp, err := PubFingerprintFromSigningKey(b)
		clear(b)
		if err != nil || fp != kr.PubSHA256 {
			return false
		}
		matched = true
	}
	return matched
}

// RestoreCustodyNote is the closing line of a verified restore. It says key
// custody is intact only when the key serve will use for every sealer matches the
// probe the source recorded under its own key, or, for an older bundle without
// probes, when serve reads the file kept in the source's own data dir (same, from
// SameInstallation). Otherwise
// what the source sealed may not open, and the line names each key, where serve
// reads it and why. It never contains "key custody intact" then, so a script that
// looks for that phrase is not misled.
func RestoreCustodyNote(verdict string, m *Manifest, dataDir string, same bool, getenv func(string) string) string {
	probes := map[string]string{}
	for _, p := range m.SealerProbes {
		probes[p.Name] = p.Probe
	}
	var bad []string
	for _, k := range SealerKeyFiles {
		key, from, err := SealerKeyInEffect(dataDir, k.Name, k.Env, getenv)
		probe, recorded := probes[k.Name]
		var why string
		var readErr *fs.PathError
		switch {
		case errors.Is(err, ErrStoreKeyRotationInterrupted):
			why = from + " is left from an interrupted rotation of the store's key: run `olivares keys rotate-store` to finish it, or with --abandon to return to the key in effect before it"
		case errors.As(err, &readErr):
			why = from + " cannot be read: " + readErr.Err.Error()
		case err != nil:
			why = from + " is not a valid key"
		case recorded && probe == "":
			why = "dr backup had no valid key for it"
		case recorded && key == nil:
			why = from + " is missing"
		case recorded:
			if !hmac.Equal([]byte(SealerKeyProbe(key, k.Name)), []byte(probe)) {
				why = from + " is not the source's key"
				if k.Name == SecretStoreKeyFile {
					// The one sealer key IT can change (`olivares keys rotate-store`).
					why += " (a backup taken before a rotation of the store's key opens only with the key in effect before it, and one taken after it only with the new key)"
				}
			}
		case len(m.SealerProbes) > 0:
			why = "the backup recorded no probe for it"
		case same && key != nil && from != k.Env:
			// An older bundle over the source's own data dir, which kept its file.
		default:
			why = "this older bundle cannot confirm " + from
		}
		clear(key)
		if why != "" {
			bad = append(bad, fmt.Sprintf("%s (%s): %s", k.Name, k.Env, why))
		}
	}
	if len(bad) == 0 {
		return verdict + ": ledger continuity and key custody intact"
	}
	return fmt.Sprintf("%s: ledger continuity and signing keys intact, but sealer keys NOT restored: %s. "+
		"Provider keys, runtime secrets, TOTP enrolments, SSO and eventing secrets sealed on the source open "+
		"only under the source's keys. Put the source's key files in %s (mode 0600) with the variables unset, "+
		"or set the variables to the source's keys, before you start serve",
		verdict, strings.Join(bad, "; "), dataDir)
}
