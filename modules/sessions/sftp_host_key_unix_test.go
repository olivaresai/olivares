// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/secure/securetest"
)

// The SFTP host key is on the disk before anyone is given its fingerprint, and an empty file, which
// is what a power cut left of one written before that, does not keep SFTP off: a new key takes
// its place. A file that holds anything else is never replaced, and the refusal names it.
func TestSFTPHostKeySurvivesAPowerCut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sftp-host-key")
	disk := securetest.Watch(t)
	made, err := loadOrCreateHostKey(path)
	if err != nil {
		t.Fatal(err)
	}
	disk.MustSurvive(t, path)
	again, err := loadOrCreateHostKey(path)
	if err != nil || !bytes.Equal(again.PublicKey().Marshal(), made.PublicKey().Marshal()) {
		t.Fatalf("the next start reads another key (%v)", err)
	}

	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	fresh, err := loadOrCreateHostKey(path)
	if err != nil {
		t.Fatalf("a start over an empty host key: %v", err)
	}
	disk.MustSurvive(t, path)
	if again, err = loadOrCreateHostKey(path); err != nil || !bytes.Equal(again.PublicKey().Marshal(), fresh.PublicKey().Marshal()) {
		t.Fatalf("the start after it reads another key (%v)", err)
	}

	if err := os.WriteFile(path, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrCreateHostKey(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("a file that is no host key: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "not a key" {
		t.Fatalf("it was replaced: %q", b)
	}
}
