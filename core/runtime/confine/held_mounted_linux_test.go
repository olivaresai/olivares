// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// On Landlock ABI 1 and 2 a held read-only folder is kept from truncation only by a read-only
// bind in the child's mount namespace. The engine marks the policy SealedByMounts when it adds
// those binds; where the child starts, the mark is not taken on trust: each folder, reached by
// its name, must be the held directory itself and on a read-only mount.
func TestAHeldReadOnlyFolderOnABI2IsKeptOnlyWhenItIsBoundReadOnly(t *testing.T) {
	dir := t.TempDir()
	if ReadOnlyMounted(dir) {
		t.Skip("this host's temporary directory is on a read-only mount")
	}
	held, err := OpenDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	abi2 := State{Mode: ModeLandlock, ABI: 2}
	var host *HostLimitError

	p := Policy{SealedFiles: []*os.File{held}}
	if err := p.validateHeldABI(abi2); !errors.As(err, &host) || !strings.Contains(err.Error(), "Landlock ABI 3") {
		t.Fatalf("an unbound held folder on ABI 2 = %v, want a refusal naming the host's limit", err)
	}
	p.SealedByMounts = true
	if err := p.validateHeldABI(abi2); err != nil {
		t.Fatalf("the engine refused the folder it binds read-only: %v", err)
	}
	if err := p.validateHeldMounted(abi2); !errors.As(err, &host) || !strings.Contains(err.Error(), dir) {
		t.Fatalf("a folder marked bound but on a writable mount = %v, want a refusal naming it", err)
	}
	if err := p.validateHeldMounted(State{Mode: ModeLandlock, ABI: 3}); err != nil {
		t.Fatalf("ABI 3 needs no bind: %v", err)
	}

	// The name now reaches another directory: the handle's own directory is the one checked.
	moved := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p.Sealed = nil
	if err := p.validateHeldMounted(abi2); !errors.As(err, &host) {
		t.Fatalf("a held folder whose name reaches another directory = %v, want a refusal", err)
	}
}
