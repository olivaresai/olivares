// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Opening a FIFO without O_NONBLOCK hangs inside open(2) before f.Stat() can reject non-regular
// files. Both readMountedSecret and readActivationKeySecret (--key-file) must refuse a FIFO (and
// a symlink pointing to a FIFO) immediately without blocking.
func TestReadMountedSecretAndKeyFileRejectFIFOWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "secret.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	link := filepath.Join(dir, "link.fifo")
	if err := os.Symlink(fifo, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	assertImmediateRefusal := func(name string, fn func() error) {
		t.Helper()
		errCh := make(chan error, 1)
		go func() {
			errCh <- fn()
		}()
		select {
		case err := <-errCh:
			if err == nil || !strings.Contains(err.Error(), "not a regular file") {
				t.Fatalf("%s = %v, want immediate 'not a regular file' refusal", name, err)
			}
		case <-time.After(500 * time.Millisecond):
			// Unblock the reader so the goroutine exits cleanly even when testing red-before.
			if w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				_ = w.Close()
			}
			<-errCh
			t.Fatalf("%s blocked on FIFO instead of refusing immediately", name)
		}
	}

	assertImmediateRefusal("readMountedSecret(fifo)", func() error {
		_, err := readMountedSecret(fifo, 4<<10)
		return err
	})
	assertImmediateRefusal("readMountedSecret(symlink->fifo)", func() error {
		_, err := readMountedSecret(link, 4<<10)
		return err
	})
	assertImmediateRefusal("readActivationKeySecret(--key-file fifo)", func() error {
		_, err := readActivationKeySecret(newActivateCmd(), nil, fifo)
		return err
	})
}

// Outside containers and pods, reexecBinary must ignore OLIVARES_HANDED_OVER_FROM so bare-metal
// and systemd hosts never redirect syscall.Exec via an environment variable.
func TestReexecBinaryIgnoresHandedOverFromOutsideContainers(t *testing.T) {
	origIn, origPod := inContainer, inPod
	t.Cleanup(func() { inContainer, inPod = origIn, origPod })

	dir := t.TempDir()
	imageBin := filepath.Join(dir, "image-olivares")
	otaBin := filepath.Join(dir, "ota-olivares")
	if err := os.WriteFile(imageBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otaBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(envHandedOverFrom, imageBin)

	inContainer = func() bool { return false }
	inPod = func() bool { return false }
	if got := reexecBinary(otaBin); got != otaBin {
		t.Fatalf("bare-metal reexecBinary = %q, want %q (must ignore %s)", got, otaBin, envHandedOverFrom)
	}

	inContainer = func() bool { return true }
	if got := reexecBinary(otaBin); got != imageBin {
		t.Fatalf("container reexecBinary = %q, want %q", got, imageBin)
	}
}

// During a release-day window, sending SIGHUP triggers an immediate channel recheck and handover
// restart without waiting for the hourly tick.
func TestWatchLicensedBuildRechecksOnSIGHUP(t *testing.T) {
	isolateTemp(t)
	asCommunityEdition(t)
	ch := newLicensedChannel(t)
	ch.publish("1.8.0", []byte("business 1.8.0"), true)
	asVersion(t, "1.8.0")

	origIn, origPod, origBin := inContainer, inPod, runningBinary
	t.Cleanup(func() {
		inContainer, inPod, runningBinary = origIn, origPod, origBin
	})
	inContainer = func() bool { return true }
	inPod = func() bool { return false }
	runningBinary = func() (string, error) { return "/usr/local/bin/olivares", nil }

	dir := activatedVolume(t)
	t.Setenv(envActivationKeyFile, "")
	t.Setenv(envLicensedBuildRecheck, "1h")

	// Guard SIGHUP in the test process before spawning the watcher so sending SIGHUP never
	// terminates the test binary even before watchLicensedBuild registers its own handler.
	guard := make(chan os.Signal, 1)
	signal.Notify(guard, syscall.SIGHUP)
	defer signal.Stop(guard)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	restart := &selfRestart{cancel: cancel}
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchLicensedBuild(ctx, dir, restart, nil)
	}()

	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	pulse := time.NewTicker(40 * time.Millisecond)
	defer pulse.Stop()
	for {
		select {
		case <-done:
			if got := appliedLicensedVersion(dir); got != "1.8.0" {
				t.Fatalf("SIGHUP did not fetch licensed build: applied = %q", got)
			}
			if reason := restart.requested(); !strings.Contains(reason, "1.8.0") {
				t.Fatalf("SIGHUP did not request handover restart: reason = %q", reason)
			}
			return
		case <-deadline.C:
			cancel()
			<-done
			t.Fatal("timed out waiting for watchLicensedBuild to fetch and restart on SIGHUP")
		case <-pulse.C:
			_ = syscall.Kill(os.Getpid(), syscall.SIGHUP)
		}
	}
}
