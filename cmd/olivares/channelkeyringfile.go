// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// The descriptor-checked read of a local K3 keyring, moved unchanged from the licensed
// custody (communicationsealercustody.go) so every build carries it. What an earlier
// release stored is backed up and restored in every edition (EDITIONS rule 5): below
// Engineer dr backup reads a stored keyring with the same checks and seals it under the
// bundle cipher, and nothing opens it or composes a channel from it.

const communicationContentMaxKeyring = 1 << 20

var errCommunicationContentSealer = errors.New("communication content sealer unavailable")

func readCommunicationContentKeyring(path string) ([]byte, error) {
	// O_NONBLOCK is inert for regular files but prevents a path naming (or being
	// swapped to) a FIFO from wedging boot before the same-descriptor fstat can
	// reject it. Symlinks remain supported for Kubernetes Secret projections;
	// fstat always judges the opened target, never a pre-open pathname snapshot.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) //nolint:gosec // explicit operator path
	if err != nil {
		return nil, fmt.Errorf("%w: open keyring %s: %w", errCommunicationContentSealer, path, err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("%w: fstat keyring %s: %w", errCommunicationContentSealer, path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: keyring %s is not a regular file",
			errCommunicationContentSealer, path)
	}
	mode := info.Mode()
	permissions := mode.Perm()
	// Allow only 0400/0440 secret mounts and their owner-writable 0600/0640
	// counterparts. Every other ordinary or special permission shape is denied.
	if mode&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return nil, fmt.Errorf("%w: refusing keyring %s with special permission bits",
			errCommunicationContentSealer, path)
	}
	switch permissions {
	case 0o400, 0o440, 0o600, 0o640:
		// Exact allowlist: shared read-only Secret mounts and owner-writable
		// equivalents, with no execute or world access.
	default:
		return nil, fmt.Errorf("%w: refusing keyring %s with permissions %04o (use 0400, 0440, 0600, or 0640)",
			errCommunicationContentSealer, path, permissions)
	}
	if info.Size() <= 0 || info.Size() > communicationContentMaxKeyring {
		return nil, fmt.Errorf("%w: keyring %s size is outside 1..%d bytes",
			errCommunicationContentSealer, path, communicationContentMaxKeyring)
	}
	raw, err := io.ReadAll(io.LimitReader(f, communicationContentMaxKeyring+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read keyring %s: %w", errCommunicationContentSealer, path, err)
	}
	if len(raw) == 0 || len(raw) > communicationContentMaxKeyring {
		return nil, fmt.Errorf("%w: keyring %s changed to an invalid size while being read",
			errCommunicationContentSealer, path)
	}
	return raw, nil
}
