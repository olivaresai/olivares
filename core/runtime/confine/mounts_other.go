// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package confine

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

// WrapMounts: mounts are Linux's; elsewhere the child runs without them.
func WrapMounts(*exec.Cmd, Mounts) error {
	return fmt.Errorf("%w (%s)", ErrMountsUnavailable, runtime.GOOS)
}

// KeepRestReadOnly does nothing off Linux, where no child is confined.
func KeepRestReadOnly(*exec.Cmd, Policy) (string, error) { return "", nil }

// CheckRestReadOnly is nil off Linux, where no child is confined.
func CheckRestReadOnly(string) error { return nil }

// RestReadOnlyAnswer is empty off Linux.
func RestReadOnlyAnswer() (given bool, refused error) { return false, nil }

// MountsUnavailable: mount namespaces are Linux's.
func MountsUnavailable() error { return fmt.Errorf("%w (%s)", ErrMountsUnavailable, runtime.GOOS) }

// ReadOnlyBindUnavailable is nil off Linux: there are no mounts to bind (MountsUnavailable says so).
func ReadOnlyBindUnavailable(string) error { return nil }

// ReadOnlyMounted: no read-only bind is made off Linux.
func ReadOnlyMounted(string) bool { return false }

// ConsumeMounts returns args unchanged: no other system produces the layer.
func ConsumeMounts(args []string) ([]string, error) { return args, nil }

// UserBusExposed is false off Linux: the user bus is systemd's.
func UserBusExposed(*exec.Cmd) bool { return false }

// HideUserBus does nothing off Linux.
func HideUserBus(*exec.Cmd) error { return nil }

// OwnSSHClientConfig is Linux's: elsewhere there is no user namespace to hide root in.
func OwnSSHClientConfig(*exec.Cmd) error { return nil }

// UserBusUnhideable is nil off Linux: there is no user manager to hide.
func UserBusUnhideable() error { return nil }

// UserBusDirs is empty off Linux.
func UserBusDirs() []string { return nil }

// ProbeCover: mount namespaces are Linux's.
func ProbeCover(string) error { return fmt.Errorf("%w (%s)", ErrMountsUnavailable, runtime.GOOS) }

// IsMountsProbe is always false off Linux.
func IsMountsProbe([]string) bool { return false }

// RunMountsProbe is never reached off Linux.
func RunMountsProbe([]string) int { return 126 }

// PrivateProcesses: PID namespaces are Linux's; elsewhere the child runs without them.
func PrivateProcesses(*exec.Cmd) error {
	return fmt.Errorf("%w (%s)", ErrProcessViewUnavailable, runtime.GOOS)
}

// ProcessViewUnavailable: PID namespaces are Linux's.
func ProcessViewUnavailable() error {
	return fmt.Errorf("%w (%s)", ErrProcessViewUnavailable, runtime.GOOS)
}

// HasPrivateProcesses is always false off Linux.
func HasPrivateProcesses(*exec.Cmd) bool { return false }

// MountPrivateProc is never reached off Linux.
func MountPrivateProc() error { return fmt.Errorf("%w (%s)", ErrProcessViewUnavailable, runtime.GOOS) }

// MountPrivateTemp is never reached off Linux.
func MountPrivateTemp(PrivateTemp) error {
	return fmt.Errorf("%w (%s)", ErrProcessViewUnavailable, runtime.GOOS)
}

// KeepsHostSharedMemory is always false off Linux: there is no private view of processes.
func KeepsHostSharedMemory(string, string) bool { return false }

// IsProcessViewProbe is always false off Linux.
func IsProcessViewProbe([]string) bool { return false }

// RunProcessViewProbe is never reached off Linux.
func RunProcessViewProbe() int { return 126 }

// SealedKept: no read-only bind is made off Linux.
func SealedKept(string) bool { return false }

// MkdirToolHome is os.MkdirAll off Linux: there are no SELinux types to give.
func MkdirToolHome(dir string, mode os.FileMode) error { return os.MkdirAll(dir, mode) }
