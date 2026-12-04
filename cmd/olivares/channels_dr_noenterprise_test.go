// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// lockedLog is a log sink the serving engine's goroutines may write while the test reads it.
type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) Bytes() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]byte(nil), l.buf.Bytes()...)
}

// communityStoredKeyring writes a local K3 keyring as a Community server upgraded from 0.9
// holds it (channels were Community there; EDITIONS 3.15 moved them to Engineer). This build
// never opens one, so the bytes are a stand-in that carries a secret no output may show.
func communityStoredKeyring(t *testing.T, dir, name string, mode os.FileMode) (content []byte, secret string) {
	t.Helper()
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	secret = hex.EncodeToString(raw)
	content = []byte(`{"format":"stored-by-0.9","keys":[{"version":1,"key":"` + secret + `"}]}` + "\n")
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return content, secret
}

// What an earlier release stored is backed up and restored in every edition (EDITIONS rule
// 5): a Community backup carries the local K3 keyrings an upgraded server holds, sealed
// under the bundle cipher as the licensed build seals them (communicationdr_test.go), a
// restore on a clean second server writes them back byte for byte, and the channel feature
// stays refused there: 403 edition_required naming Engineer.
func TestCommunityBackupCarriesAStoredK3KeyringAndTheChannelsStayRefused(t *testing.T) {
	previous := version
	version = "1.9.0" // the manifest needs an orderable version (cmd_dr_test.go)
	t.Cleanup(func() { version = previous })
	logs := &lockedLog{}
	defaultLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(defaultLog) })

	src := t.TempDir()
	seedDataDir(t, src)
	stored := map[string][]byte{}
	var secrets []string
	for _, name := range []string{localCommunicationContentKeyFile, localCommunicationCursorKeyFile} {
		content, secret := communityStoredKeyring(t, src, name, 0o600)
		stored[name] = content
		secrets = append(secrets, secret)
	}
	pf := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pf, []byte("a strong DR passphrase"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "k3.drbundle")
	argv := []string{"backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf}
	backupOut, err := runDR(t, argv...)
	if err != nil {
		t.Fatalf("a Community backup of an upgraded data dir that holds the K3 keyrings failed: %v\n%s", err, backupOut)
	}

	// The bundle contains both keyrings, each sealed: its bytes hold no secret in plain text.
	inspectOut, err := runDR(t, "inspect", "--in", bundle)
	if err != nil {
		t.Fatalf("inspect: %v\n%s", err, inspectOut)
	}
	for name := range stored {
		if !strings.Contains(inspectOut, `"keys/`+name+`.enc"`) {
			t.Fatalf("the bundle's manifest does not list keys/%s.enc:\n%s", name, inspectOut)
		}
	}
	sealed, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}

	// A clean second server: the source is gone.
	if err := os.RemoveAll(src); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	restoreOut, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf)
	if err != nil {
		t.Fatalf("restore on a clean second server: %v\n%s", err, restoreOut)
	}
	for name, want := range stored {
		path := filepath.Join(dst, name)
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("the restore did not write %s: %v", name, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("restored %s differs from the stored bytes", name)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("restored %s mode = %v; want 0600", name, info.Mode().Perm())
		}
	}

	// The restored server still refuses the channel feature.
	prepareCompositionTestBoot(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	eng, err := boot(ctx, bootConfig{Engine: "sqlite", DataDir: dst, Version: version,
		Logger: slog.Default(), NoIngest: true, ServeMode: true})
	if err != nil {
		t.Fatalf("boot the restored server: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.authr.BootstrapSuperadmin(ctx, "restored@example.invalid", "restored-fixture-1234"); err != nil {
		t.Fatal(err)
	}
	token, _, err := eng.authr.Login(ctx, "restored@example.invalid", "restored-fixture-1234", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, h: eng.api.Handler(), st: eng.store, adminToken: token,
		tenantA: createOrganizationFixture(t, eng.store, "Restored", "restored").TenantID.String()}
	for _, path := range []string{"/v1/m/sessions/channels", "/v1/m/sessions/inbox"} {
		code, raw := h.req("GET", path, h.adminToken, h.tenantA, nil)
		wantEditionRefusal(t, "GET", path, code, raw, "channels", "Messaging between agents and people is part of Olivares AI Engineer.")
	}

	// The secret material is handled as the licensed build handles it: sealed at rest in the
	// bundle, in no output or log of the backup, the restore or the restored boot, and in no
	// argument (the backup reads it from the data dir; no dr flag takes key material).
	for _, secret := range secrets {
		for where, text := range map[string][]byte{
			"the bundle": sealed, "the backup's output": []byte(backupOut), "the restore's output": []byte(restoreOut),
			"the logs": logs.Bytes(), "the backup's arguments": []byte(strings.Join(argv, " ")),
		} {
			if bytes.Contains(text, []byte(secret)) {
				t.Fatalf("%s holds a keyring secret in plain text", where)
			}
		}
	}
	for _, sub := range newDRCmd().Commands() {
		if sub.Name() != "backup" && sub.Name() != "restore" {
			continue
		}
		for _, name := range []string{"keyring", "communication", "content-key", "cursor-key"} {
			if sub.Flags().Lookup(name) != nil || sub.Flags().Lookup(name+"-file") != nil {
				t.Fatalf("dr %s takes key material in argv: --%s", sub.Name(), name)
			}
		}
	}
}

// A keyring the licensed build refuses to back up, the Community build refuses as well and
// for the same reason: a permission wider than 0640 (communicationdr_test.go "permissions").
// The refusal names the file and never shows its secret, and no bundle is written.
func TestCommunityBackupRefusesAK3KeyringAsTheLicensedBuildDoes(t *testing.T) {
	src := t.TempDir()
	seedDataDir(t, src)
	_, secret := communityStoredKeyring(t, src, localCommunicationContentKeyFile, 0o644)
	communityStoredKeyring(t, src, localCommunicationCursorKeyFile, 0o600)
	pf := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pf, []byte("a strong DR passphrase"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "k3.drbundle")
	out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf)
	if err == nil {
		t.Fatalf("a Community backup carried a world-readable K3 keyring:\n%s", out)
	}
	msg := err.Error() + out
	if !strings.Contains(msg, localCommunicationContentKeyFile) || !strings.Contains(msg, "permissions 0644") ||
		strings.Contains(msg, errChannelsEdition.Error()) {
		t.Fatalf("backup refusal = %v\n%s; want the licensed build's permission refusal naming the keyring", err, out)
	}
	if strings.Contains(msg, secret) {
		t.Fatal("the refusal shows the keyring's secret")
	}
	if _, err := os.Stat(bundle); !os.IsNotExist(err) {
		t.Fatalf("a refused backup wrote a bundle: %v", err)
	}
}
