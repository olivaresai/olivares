// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// setupTokenBytes is the entropy of a setup token (256 bits).
const setupTokenBytes = 32

// setupPrefix prefixes the setup token so it is recognizable in operator output.
const setupPrefix = "olst_"

var setupB32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// SetupToken manages the first-boot setup token at a fixed path. Only the SHA-256
// of the token is persisted (0600), so the file leaking does not reveal the
// token; the plaintext is returned exactly once, to be printed to stdout.
type SetupToken struct {
	path string
}

// NewSetupToken manages the setup token stored at path.
func NewSetupToken(path string) *SetupToken { return &SetupToken{path: path} }

// Exists reports whether a setup token is currently active. A token that cannot be
// looked at counts as absent, which is right for the engine (it owns the file, and
// Verify must fail closed) and wrong for a caller that reports on the state: that
// caller uses Check.
func (s *SetupToken) Exists() bool {
	active, err := s.Check()
	return err == nil && active
}

// Check is Exists that does not mistake "could not look" for "no token". Only a
// missing file is absent; any other failure to stat it (a data directory the caller
// has no search permission on) is returned, because the state is then unknown.
func (s *SetupToken) Check() (active bool, err error) {
	info, err := os.Stat(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular(), nil
}

// Ensure mints a setup token if none exists, returning the plaintext to print
// once (created=true). If one already exists it returns created=false and no
// plaintext (the original was shown at mint time and cannot be recovered).
func (s *SetupToken) Ensure() (plaintext string, created bool, err error) {
	return s.EnsureAs(-1, -1)
}

// EnsureAs is Ensure for a process that mints on the engine's behalf, such as root
// running `olivares first-boot --new-token`: the token file belongs to uid:gid, the
// account the engine reads it as, from the moment it exists. A negative uid keeps the
// caller's own account, which is Ensure.
func (s *SetupToken) EnsureAs(uid, gid int) (plaintext string, created bool, err error) {
	if s.Exists() {
		return "", false, nil
	}
	raw := make([]byte, setupTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", false, fmt.Errorf("secure: read entropy: %w", err)
	}
	token := setupPrefix + setupB32.EncodeToString(raw)
	// Of servers that start together on one data directory only one shows a token: the one that counts.
	made, err := createOnce(s.path, setupTokenRecord(token), keyFilePerm, uid, gid)
	if err != nil || !made {
		return "", false, err
	}
	return token, true, nil
}

// setupTokenRecord is what the token file holds of token: its hash.
func setupTokenRecord(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return []byte(setupB32.EncodeToString(sum[:]) + "\n")
}

// Choose puts in force the setup token the deployment chose, so that the person who installs
// has it already instead of reading a minted one from the engine's output. Only its hash is
// stored, as for a minted token, and it replaces any other token in force. A token somebody
// else could guess is refused with ErrSetupTokenGuessable: whoever presents it first becomes
// the administrator.
func (s *SetupToken) Choose(token string) error {
	if why := guessableSetupToken(token); why != "" {
		return fmt.Errorf("%w: %s", ErrSetupTokenGuessable, why)
	}
	if s.Verify(token) {
		return nil
	}
	return writeSecret(s.path, setupTokenRecord(token))
}

// ErrSetupTokenGuessable is Choose's refusal; the text after it says why and never holds the token.
var ErrSetupTokenGuessable = errors.New("the setup token can be guessed")

// chosenSetupTokenMin is the shortest token a deployment may choose: 32 characters carry 128
// bits even in hexadecimal, the smallest alphabet the generators of deployment platforms use.
const chosenSetupTokenMin = 32

// placeholderToken matches what templates and examples write where a generated value belongs.
var placeholderToken = regexp.MustCompile(`(?i)change.?(me|this)|replace.?(me|this|with)|your[-_ .]|placeholder|example|password`)

// guessableSetupToken says why token must not be the setup token, or "".
func guessableSetupToken(token string) string {
	if len(token) < chosenSetupTokenMin {
		return fmt.Sprintf("it is shorter than %d characters", chosenSetupTokenMin)
	}
	if strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "it has a space or a character outside ASCII"
	}
	if placeholderToken.MatchString(token) {
		return "it is a placeholder"
	}
	// A word written several times, or a series such as 0123456789, goes from one character to
	// the next in few different ways; random characters hardly ever repeat one.
	steps := map[[2]int]bool{}
	for i := 2; i < len(token); i++ {
		steps[[2]int{int(token[i-1]) - int(token[i-2]), int(token[i]) - int(token[i-1])}] = true
	}
	if len(steps) < chosenSetupTokenMin/2 {
		return "it repeats itself or follows a series"
	}
	return ""
}

// ErrSetupTokenUnreadable is Match's refusal when the token file exists but this
// process cannot read a token hash from it: another account owns it, its mode is
// wider than 0600, or it does not hold a SHA-256. No presented token can match then,
// and the reason is the deployment's, not the caller's.
var ErrSetupTokenUnreadable = errors.New("secure: the setup token file cannot be read")

// Verify reports whether presented matches the active setup token, in constant
// time. It is false if no token is active or the token cannot be read.
func (s *SetupToken) Verify(presented string) bool {
	ok, err := s.Match(presented)
	return ok && err == nil
}

// Match is Verify that tells an unreadable token from a wrong one: it returns
// ErrSetupTokenUnreadable, wrapping the cause with the path and the errno, when the
// file is there and no token hash can be read from it. A missing or consumed token
// is (false, nil).
func (s *SetupToken) Match(presented string) (bool, error) {
	active, err := s.Check()
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrSetupTokenUnreadable, err)
	}
	if !active {
		return false, nil
	}
	b, err := readSecret(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // consumed since Check
	}
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrSetupTokenUnreadable, err)
	}
	want, err := setupB32.DecodeString(strings.TrimSpace(string(b)))
	if err == nil && len(want) != sha256.Size {
		err = fmt.Errorf("%d bytes, not %d", len(want), sha256.Size)
	}
	if err != nil {
		return false, fmt.Errorf("%w: %s does not hold a setup token hash: %w", ErrSetupTokenUnreadable, s.path, err)
	}
	got := sha256.Sum256([]byte(presented))
	return subtle.ConstantTimeCompare(got[:], want) == 1, nil
}

// Consume invalidates the setup token (single-use), called after the first
// superadmin is created, and says that setup completed (notifySetupComplete). It is
// idempotent.
func (s *SetupToken) Consume() error {
	if err := os.Remove(s.path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("secure: consume setup token: %w", err)
	}
	notifySetupComplete(s.path)
	return nil
}

// Retire removes the setup token WITHOUT saying that setup completed: what a caller does
// that mints a replacement while no administrator exists (`olivares first-boot
// --new-token`). Consume's marker there told Olivares AI Server's desktop that setup was
// done, so it cleared the setup address from the login screen while setup was still
// pending, and a root caller left the marker root-owned in the engine's data directory.
// It is idempotent.
func (s *SetupToken) Retire() error {
	if err := os.Remove(s.path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("secure: retire setup token: %w", err)
	}
	return nil
}

// markerEUID and chownMarker are the effective uid notifySetupComplete acts as and how
// it gives the staged marker away; package state so a test can stand in for root.
var (
	markerEUID  = os.Geteuid
	chownMarker = func(f *os.File, uid, gid int) error { return f.Chown(uid, gid) }
)

// notifySetupComplete publishes an empty marker under <data-dir>/public/setup.complete when the
// sibling public directory exists, so systemd path units on Olivares AI Server clear the GNOME
// login banner and first-login notice without reading private engine state.
func notifySetupComplete(tokenPath string) {
	if filepath.Base(tokenPath) != "setup.token" {
		return
	}
	dir := filepath.Join(filepath.Dir(tokenPath), "public")
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
		return
	}
	f, err := os.CreateTemp(dir, ".olivares-setup-complete-*")
	if err != nil {
		return
	}
	name := f.Name()
	if err := f.Chmod(0o644); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return
	}
	// Root (a restore run as root) writes the marker as the account that owns public/,
	// the engine's, as the engine's own write would be: never a root-owned entry in the
	// engine's data directory. Given through the staging
	// descriptor before the rename publishes it; a marker that cannot be given away is
	// not published.
	if markerEUID() == 0 {
		if uid, gid, ok := markerOwner(info); ok && uid != 0 {
			if err := chownMarker(f, uid, gid); err != nil {
				_ = f.Close()
				_ = os.Remove(name)
				return
			}
		}
	}
	_ = f.Sync()
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return
	}
	if err := os.Rename(name, filepath.Join(dir, "setup.complete")); err != nil {
		_ = os.Remove(name)
	}
}
