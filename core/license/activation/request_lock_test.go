// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The request lock orders the writers of one data directory: a second one waits, says so once, and
// runs when the first releases; one that waits past RequestWait sends nothing
// (ErrActivationInProgress); a wait ends with its context; the lock file is 0644, and something
// other than a regular file at its path is refused without being opened.
func TestTheRequestLockOrdersTheWriters(t *testing.T) {
	dir := t.TempDir()
	release, err := Serialize(context.Background(), dir, func() { t.Error("the first holder waited") })
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, RequestLockFile))
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("request lock file: %v %v, want 0644 so that the engine's account and root both open it", err, info)
	}
	waited := 0
	got := make(chan error, 1)
	go func() {
		r, err := Serialize(context.Background(), dir, func() { waited++ })
		if err == nil {
			r()
		}
		got <- err
	}()
	select {
	case err := <-got:
		t.Fatalf("the second writer did not wait for the first: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	release()
	release() // a second release is harmless
	if err := <-got; err != nil || waited != 1 {
		t.Fatalf("the second writer: %v, said it waited %d times, want once", err, waited)
	}

	held, _ := Serialize(context.Background(), dir, nil)
	defer held()
	orig := RequestWait
	t.Cleanup(func() { RequestWait = orig })
	RequestWait = 100 * time.Millisecond
	if _, err := Serialize(context.Background(), dir, nil); !errors.Is(err, ErrActivationInProgress) {
		t.Fatalf("a wait past RequestWait: %v, want ErrActivationInProgress", err)
	}
	RequestWait = time.Minute
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := Serialize(ctx, dir, nil); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrActivationInProgress) {
		t.Fatalf("a wait whose context ended: %v", err)
	}

	planted := t.TempDir()
	if err := os.Symlink(filepath.Join(planted, "elsewhere"), filepath.Join(planted, RequestLockFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := Serialize(context.Background(), planted, nil); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("a symbolic link at the lock's path: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(planted, "elsewhere")); err == nil {
		t.Fatal("the lock followed a symbolic link and created its target")
	}
}

// A holder that dies (a crash, kill -9, an engine stopped mid-request) never leaves the lock held:
// the kernel drops a flock with its last descriptor, and the next writer takes it at once.
func TestADeadHolderNeverLeavesTheRequestLockHeld(t *testing.T) {
	if os.Getenv("OLV_HOLDER_HELPER") != "" {
		t.Skip("helper")
	}
	dir := t.TempDir()
	c := execTestHelper(t, "TestRequestLockHolderHelper", "OLV_HOLDER_HELPER=1", "OLV_HOLDER_DIR="+dir)
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	if !strings.Contains(line, "held") {
		_ = c.Process.Kill()
		t.Fatalf("the holder did not take the lock: %q", line)
	}
	orig := RequestWait
	t.Cleanup(func() { RequestWait = orig })
	RequestWait = 200 * time.Millisecond
	if _, err := Serialize(context.Background(), dir, nil); !errors.Is(err, ErrActivationInProgress) {
		t.Fatalf("while another process holds it: %v, want ErrActivationInProgress", err)
	}
	_ = c.Process.Kill()
	_ = c.Wait()
	RequestWait = 5 * time.Second
	start := time.Now()
	release, err := Serialize(context.Background(), dir, nil)
	if err != nil {
		t.Fatalf("after its holder died: %v", err)
	}
	release()
	if d := time.Since(start); d > time.Second {
		t.Fatalf("the lock was released %v after its holder died", d)
	}
}

func TestRequestLockHolderHelper(t *testing.T) {
	if os.Getenv("OLV_HOLDER_HELPER") == "" {
		return
	}
	if _, err := Serialize(context.Background(), os.Getenv("OLV_HOLDER_DIR"), nil); err != nil {
		t.Fatal(err)
	}
	_, _ = os.Stdout.WriteString("held\n")
	time.Sleep(time.Minute) // killed by the test
}

// Past maxHeld renewals held for a clock far behind, the earliest are kept: they bridge from the
// license in place, and the latest is answered again at the next renewal.
func TestTheHeldRenewalsKeepTheEarliest(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now().UTC().Truncate(time.Second)
	dir, _, _ := activatedServer(t, priv, now)
	inst := "inst_0123456789abcdef01234567"
	var held []HeldRenewal
	for i := 1; i <= maxHeld; i++ {
		at := now.Add(time.Duration(i) * time.Hour)
		held = append(held, HeldRenewal{License: signTestCred(t, priv, inst, at, 72*time.Hour), ValidFrom: at, ReceivedAt: now})
	}
	if err := Update(dir, func(tx *Tx) error {
		next := *tx.State
		next.Held = held
		return tx.WriteState(&next)
	}); err != nil {
		t.Fatal(err)
	}
	st, _, _ := ReadRefreshState(dir)
	at := now.Add(time.Duration(maxHeld+1) * time.Hour)
	acc, err := Accept(dir, []ed25519.PublicKey{pub}, Answer{
		InstanceID:   inst,
		RefreshToken: st.RefreshToken,
		License:      signTestCred(t, priv, inst, at, 72*time.Hour),
		RefreshAfter: now.Add(12 * time.Hour),
	}, st, "", now)
	if err != nil || acc.Outcome != AcceptHeld {
		t.Fatalf("Accept: %+v %v", acc, err)
	}
	st, _, _ = ReadRefreshState(dir)
	if len(st.Held) != maxHeld || !st.Held[0].ValidFrom.Equal(now.Add(time.Hour)) {
		var starts []string
		for _, h := range st.Held {
			starts = append(starts, h.ValidFrom.Sub(now).String())
		}
		t.Fatalf("held renewals start at %v after now, want the %d earliest from 1h", starts, maxHeld)
	}
}
