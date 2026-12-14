// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// On Landlock ABI 1 and 2 (Debian 12's Linux 6.1) Landlock cannot keep a file from truncation.
// A command whose sealed paths need that protection binds them read-only in the child's own mount
// namespace, and the child starts: truncating or writing a sealed file fails with EROFS and the
// file keeps its content, while the published four-field Policy stays as it is.
func TestSealedPathsAreBoundReadOnlyWhereLandlockCannotBlockTruncation(t *testing.T) {
	requireLandlock(t)
	RequireConfined(t, coreconfine.MountsUnavailable())
	query := probe
	t.Cleanup(func() { probe = query })
	probe = func() State { return State{Mode: ModeLandlock, ABI: 2} }
	f := newFixture(t)
	skill := filepath.Join(f.folder, "SKILL.md")
	if err := os.WriteFile(skill, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := Policy{ReadWrite: []string{f.data}, Sealed: []string{f.folder}}
	cmd, state, err := CommandWithTruncateProtection(context.Background(), p, true, "/bin/sh", "-c",
		`truncate -s 0 "$1" 2>&1; echo "truncate=$?"; (: > "$1") 2>&1; echo "open-truncate=$?"; echo extra >> "$1" 2>&1; echo "append=$?"`, "sh", skill)
	if err != nil || cmd == nil {
		t.Fatalf("a sealed command on ABI 2 was refused: %v", err)
	}
	if state.Reason != "" {
		t.Fatalf("a sealed command bound read-only states a limit: %q", state.Reason)
	}
	if layer, _ := coreconfine.CommandMounts(cmd); !slices.Contains(layer.ReadOnly, f.folder) {
		t.Fatalf("the command does not bind the sealed path read-only: %+v", layer)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the bound command: %v\n%s", err, out)
	}
	got := string(out)
	for _, done := range []string{"truncate=0", "open-truncate=0", "append=0"} {
		if strings.Contains(got, done) {
			t.Fatalf("the child changed a sealed file (%s):\n%s", done, got)
		}
	}
	if !strings.Contains(got, "Read-only file system") {
		t.Fatalf("the child's writes did not meet a read-only mount:\n%s", got)
	}
	if raw, err := os.ReadFile(skill); err != nil || string(raw) != "keep me\n" {
		t.Fatalf("the sealed file is now %q (%v)", raw, err)
	}
}

// The engine keeps the sealed paths of a launch that requires it only with the binds; the helper,
// where the child starts, takes nothing on trust and checks the mounts themselves.
func TestASealedPathOnABI2IsKeptOnlyWhenItIsBoundReadOnly(t *testing.T) {
	sealed := t.TempDir()
	if coreconfine.ReadOnlyMounted(sealed) {
		t.Skip("this host's temporary directory is on a read-only mount")
	}
	abi2 := State{Mode: ModeLandlock, ABI: 2}
	var host *HostLimitError
	p := Policy{ReadWrite: []string{t.TempDir()}, Sealed: []string{sealed}}

	unbound := fmt.Errorf("%w: user namespaces refused", ErrMountsUnavailable)
	if _, err := p.validateSealedABI(abi2, true, false, unbound); !errors.As(err, &host) || !strings.Contains(err.Error(), "ABI 3") ||
		!strings.Contains(err.Error(), "mount namespace") || !strings.Contains(err.Error(), "user namespaces refused") {
		t.Fatalf("an unbound sealed path on ABI 2 = %v, want a refusal naming the host's limit", err)
	}
	if state, err := p.validateSealedABI(abi2, true, true, nil); err != nil || state.Reason != "" {
		t.Fatalf("the engine refused the path it binds read-only: %v (%q)", err, state.Reason)
	}

	if _, err := p.validateSealedMounted(abi2, true, nil); !errors.As(err, &host) || !strings.Contains(err.Error(), sealed) || !strings.Contains(err.Error(), "ABI 3") {
		t.Fatalf("the helper on an unbound sealed path = %v, want a refusal naming it", err)
	}
	if state, err := p.validateSealedMounted(abi2, false, nil); err != nil || state.Reason == "" {
		t.Fatalf("the helper on an unbound sealed path, not required = %v (%q), want a start naming the limit", err, state.Reason)
	}
	if state, err := p.validateSealedMounted(State{Mode: ModeLandlock, ABI: 3}, true, nil); err != nil || state.Reason != "" {
		t.Fatalf("ABI 3 needs no bind: %v (%q)", err, state.Reason)
	}
}

// A sealed path with a mount inside it is bound only where that mount can be made read-only too
// (mount_setattr). Elsewhere a launch that requires the protection is refused, naming the mount;
// any other starts unbound, stating the limit, and sees the whole path: nothing is hidden.
func TestASealedPathWithAMountInsideItIsRefusedWhereThatMountCannotBeMadeReadOnly(t *testing.T) {
	query, unavailable, unbindable := probe, mountsUnavailable, readOnlyBindUnavailable
	t.Cleanup(func() { probe, mountsUnavailable, readOnlyBindUnavailable = query, unavailable, unbindable })
	probe = func() State { return State{Mode: ModeLandlock, ABI: 2} }
	mountsUnavailable = func() error { return nil }
	readOnlyBindUnavailable = func(path string) error {
		return fmt.Errorf("%s has a mount inside it (%s), which this host cannot make read-only for a child without mount_setattr (Linux 5.12): function not implemented", path, filepath.Join(path, "inner"))
	}
	f := newFixture(t)
	p := Policy{ReadWrite: []string{f.data}, Sealed: []string{f.folder}}
	cmd, _, err := CommandWithTruncateProtection(context.Background(), p, true, "/bin/sh", "-c", "exit 0")
	var host *HostLimitError
	if !errors.As(err, &host) || cmd != nil || !strings.Contains(err.Error(), "mount_setattr") || !strings.Contains(err.Error(), filepath.Join(f.folder, "inner")) {
		t.Fatalf("a required launch whose sealed path holds a mount = %v, want a refusal naming the mount", err)
	}
	cmd, state, err := CommandWithTruncateProtection(context.Background(), p, false, "/bin/sh", "-c", "exit 0")
	if err != nil || state.Reason != truncationLimit {
		t.Fatalf("an unrequired launch = %v (%q), want a start that states the limit", err, state.Reason)
	}
	if layer, _ := coreconfine.CommandMounts(cmd); slices.Contains(layer.ReadOnly, f.folder) {
		t.Fatalf("an unrequired launch binds the sealed path: %+v", layer)
	}
}

// A tree bound file by file (SealFileByFile) is kept when every regular file in it is on a
// read-only mount: one with no file holds nothing to truncate, and making a name in it is
// Landlock's to refuse on every ABI. One file that is not bound refuses a launch that requires it.
func TestASealedTreeOnABI2IsKeptWhenEachOfItsFilesIsBoundReadOnly(t *testing.T) {
	tree := t.TempDir()
	if coreconfine.ReadOnlyMounted(tree) {
		t.Skip("this host's temporary directory is on a read-only mount")
	}
	abi2 := State{Mode: ModeLandlock, ABI: 2}
	p := Policy{Sealed: []string{tree}}
	if _, err := p.validateSealedMounted(abi2, true, []string{tree}); err != nil {
		t.Fatalf("an empty tree = %v, want it kept", err)
	}
	if _, err := p.validateSealedMounted(abi2, true, nil); err == nil {
		t.Fatal("the same path bound whole and not bound was kept")
	}
	if err := os.WriteFile(filepath.Join(tree, "SKILL.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var host *HostLimitError
	if _, err := p.validateSealedMounted(abi2, true, []string{tree}); !errors.As(err, &host) || !strings.Contains(err.Error(), tree) {
		t.Fatalf("a tree with a file not bound = %v, want a refusal naming it", err)
	}
}

// A sealed path's files are bound one by one, so a mount inside it needs no mount_setattr: its
// files are bound as the others are. The probe of a whole bind is asked for the held read-only
// folders only, which are bound whole; a sealed path is never refused for it.
func TestASealedPathWithAMountInsideItIsBoundFileByFile(t *testing.T) {
	query, unavailable, unbindable := probe, mountsUnavailable, readOnlyBindUnavailable
	t.Cleanup(func() { probe, mountsUnavailable, readOnlyBindUnavailable = query, unavailable, unbindable })
	probe = func() State { return State{Mode: ModeLandlock, ABI: 2} }
	mountsUnavailable = func() error { return nil }
	asked := []string{}
	readOnlyBindUnavailable = func(path string) error {
		asked = append(asked, path)
		return fmt.Errorf("%s has a mount inside it (%s), which this host cannot make read-only for a child without mount_setattr (Linux 5.12): function not implemented", path, filepath.Join(path, "inner"))
	}
	f := newFixture(t)
	p := Policy{ReadWrite: []string{f.data}, Sealed: []string{f.folder}}
	if bound, unbound := bindsSealed(probe(), p.Sealed, nil); !bound || unbound != nil {
		t.Fatalf("a sealed path = %v, %v, want it bound file by file", bound, unbound)
	}
	if len(asked) != 0 {
		t.Fatalf("the whole-bind probe was asked for a sealed path: %v", asked)
	}
	held := t.TempDir()
	if bound, unbound := bindsSealed(probe(), nil, []string{held}); bound || unbound == nil || !strings.Contains(unbound.Error(), "mount_setattr") {
		t.Fatalf("a held folder with a mount inside it = %v, %v, want it refused naming mount_setattr", bound, unbound)
	}
}
