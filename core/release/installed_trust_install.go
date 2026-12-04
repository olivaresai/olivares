// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package release

// INSTALLING THE TRUST: the provisioning side of CONTRACT.md's «Installation trust». The
// receipt the producer sealed and the pin selected for the installation are checked with
// the OTA key the binary embeds, exactly as LoadInstalledReleaseTrust will check them when
// the supply chain is read, and only then are they placed under the trust directory, owned
// by root, in one rename that also replaces a trust installed before. A refusal changes
// nothing there. A container's trust directory is a volume's mount point, which no rename can
// move: there each file is renamed into it (placeTrustFiles).

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrTrustNotEstablished wraps every refusal of a receipt and pin that do not authenticate.
var ErrTrustNotEstablished = errors.New("the receipt and the pin do not establish the installation's trust")

// TrustRefusal is the refusal of a receipt and pin: the status and reason the supply chain
// read would show for them.
type TrustRefusal struct {
	Status, Reason string
}

func (e *TrustRefusal) Error() string {
	return fmt.Sprintf("%s (%s/%s): %s", ErrTrustNotEstablished, e.Status, e.Reason, trustRefusalHint(e.Reason))
}

func (e *TrustRefusal) Unwrap() error { return ErrTrustNotEstablished }

// trustRefusalHint is the next step for each way a receipt and its pin can fail.
func trustRefusalHint(reason string) string {
	switch reason {
	case ReasonSignatureMismatch:
		return "the receipt is not signed by the OTA key of this build, or the pin names another signer"
	case ReasonIdentityMismatch:
		return "the receipt and the pin name different releases or candidate manifests, or a candidate is not pinned to the rehearsal channel"
	case ReasonUnsupported:
		return "the receipt is of a format this build does not read"
	default:
		return "a file is missing, malformed or repeats a key"
	}
}

// InstallReleaseTrust places receipt, its detached signature and pin under dir once they
// establish the installation's trust under key. owner makes the staged directory and each
// of its files owned by root before they are placed (the caller passes os.Lchown to root;
// it is refused only for a caller that is not root). dir must be absent or a directory; it
// is replaced whole, in one rename, or, when it is the root of a mount, file by file inside it.
// replaced says whether a trust was there before.
func InstallReleaseTrust(dir string, receipt, signature, pin []byte, key ed25519.PublicKey, owner func(path string) error) (trust InstalledReleaseTrust, replaced bool, err error) {
	if len(key) != ed25519.PublicKeySize {
		return trust, false, errors.New("this build embeds no OTA key, so it cannot check an installation's trust")
	}
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
		return trust, false, fmt.Errorf("%s exists and is not a directory: remove it first", dir)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return trust, false, err
	}
	// A mount point (the container's trust volume) cannot be renamed, and its parent may be a
	// read-only root filesystem: the staging directory goes inside it instead.
	mounted, err := trustDirIsMountRoot(dir)
	if err != nil {
		return trust, false, err
	}
	parent := filepath.Dir(dir)
	stageIn := dir
	if !mounted {
		stageIn = parent
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return trust, false, err
		}
	}
	stage, err := os.MkdirTemp(stageIn, ".trust-")
	if err != nil {
		return trust, false, err
	}
	// What is left at the staging path when this returns (a refused copy, or the trust the
	// exchange replaced) is removed.
	defer os.RemoveAll(stage)
	files := map[string][]byte{TrustReceiptFile: receipt, TrustReceiptSigFile: signature, TrustPinFile: pin}
	for name, b := range files {
		if err := writeSynced(filepath.Join(stage, name), b); err != nil {
			return trust, false, err
		}
	}
	staged, err := os.OpenRoot(stage)
	if err != nil {
		return trust, false, err
	}
	trust = LoadInstalledReleaseTrust(staged, key)
	staged.Close()
	if !trust.Established() {
		return trust, false, &TrustRefusal{Status: trust.Status(), Reason: trust.Reason()}
	}
	// The directory the reader opens is made root's and 0755: the staged one, or the mount point.
	opened := stage
	if mounted {
		opened = dir
	}
	if err := os.Chmod(opened, 0o755); err != nil {
		return trust, false, err
	}
	for _, p := range []string{opened, filepath.Join(stage, TrustReceiptFile), filepath.Join(stage, TrustReceiptSigFile), filepath.Join(stage, TrustPinFile)} {
		if err := owner(p); err != nil {
			return trust, false, fmt.Errorf("make %s owned by root: %w", filepath.Base(p), err)
		}
	}
	if err := syncDir(stage); err != nil {
		return trust, false, err
	}
	if mounted {
		if replaced, err = placeTrustFiles(stage, dir); err != nil {
			return trust, false, err
		}
		return trust, replaced, syncDir(dir)
	}
	if replaced, err = placeTrustDir(stage, dir); err != nil {
		return trust, false, err
	}
	return trust, replaced, syncDir(parent)
}

// writeSynced writes b to a new file at path, mode 0644 whatever the umask, and flushes it.
func writeSynced(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(b)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	return os.Chmod(path, 0o644)
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// placeTrustDir puts the staged trust directory at dir. A new one takes one rename; an
// existing one is exchanged (exchangeDirs), so a reader sees the old trust or the new one,
// never a directory missing a file. The replaced trust is left at stage for the caller to
// remove.
func placeTrustDir(stage, dir string) (replaced bool, err error) {
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return false, os.Rename(stage, dir)
	} else if err != nil {
		return false, err
	}
	return true, exchangeDirs(stage, dir)
}

// trustDirIsMountRoot says whether dir is the root of a mount (isMountRoot); a test replaces it.
var trustDirIsMountRoot = isMountRoot

// placeTrustFiles moves the three staged files into dir, a mount point that cannot itself be
// replaced. Each rename is atomic, the set is not: a reader between two of them sees a
// receipt, signature and pin that do not belong together, which it refuses as it refuses any
// mismatch, never as an established trust. The pin goes last. replaced says whether a trust
// file was there before.
func placeTrustFiles(stage, dir string) (replaced bool, err error) {
	for _, name := range []string{TrustReceiptFile, TrustReceiptSigFile, TrustPinFile} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			replaced = true
		} else if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	for _, name := range []string{TrustReceiptFile, TrustReceiptSigFile, TrustPinFile} {
		if err := os.Rename(filepath.Join(stage, name), filepath.Join(dir, name)); err != nil {
			return replaced, err
		}
	}
	return replaced, nil
}
