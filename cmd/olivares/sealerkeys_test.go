// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The four sealer keys a power cut in the first seconds after the first start left empty on
// 1.0.5 (ext4 and XFS; the public issue's window table).
var sealerKeyFilesForTest = []string{dr.SecretStoreKeyFile, dr.TOTPSeedKeyFile, dr.SSOSecretKeyFile, dr.EventingSecretKeyFile}

// startSealerTest starts the engine on dir as `olivares serve` does (a key that is not the
// store's stops it there), logging into log.
func startSealerTest(t *testing.T, dir string, log io.Writer) (*engine, error) {
	t.Helper()
	prepareCompositionTestBoot(t)
	return boot(context.Background(), bootConfig{
		DataDir: dir, Engine: "sqlite", Version: version, NoIngest: true, ServeMode: true,
		Logger: slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelWarn})),
	})
}

func mustStartSealerTest(t *testing.T, dir string, log io.Writer) *engine {
	t.Helper()
	eng, err := startSealerTest(t, dir, log)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng
}

// firstStartWithASecret is the lab's first start: the installation is made, its administrator
// signs in, and a secret is stored and acknowledged.
func firstStartWithASecret(t *testing.T) string {
	t.Helper()
	dir := seededAuditDataDir(t)
	eng := mustStartSealerTest(t, dir, io.Discard)
	if _, err := eng.authr.BootstrapSuperadmin(context.Background(), demoEmail, demoPassword); err != nil {
		t.Fatal(err)
	}
	h := eng.api.Handler()
	if code, _, raw := doDemoViewJSON(t, h, http.MethodPut, "/v1/console/secrets", consoleLogin(t, h), "",
		map[string]any{"name": "lab/power-cut", "value": "a value sealed in the first seconds"}); code != http.StatusOK {
		t.Fatalf("store the secret = %d %s", code, raw)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	return dir
}

// powerCut leaves the four sealer key files as the measured cut did: empty.
func powerCut(t *testing.T, dir string) {
	t.Helper()
	for _, name := range sealerKeyFilesForTest {
		if err := os.Truncate(filepath.Join(dir, name), 0); err != nil {
			t.Fatal(err)
		}
	}
}

func sizeOf(t *testing.T, path string) int64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

// (a) A key a cut emptied while nothing was sealed under it is replaced at the next start, on
// the disk, and the server works: the secret store records the new key (its check value of the
// lost one would otherwise stop `serve`). A file that holds anything is set aside, never overwritten.
func TestStartReplacesASealerKeyNothingWasSealedUnder(t *testing.T) {
	dir := seededAuditDataDir(t)
	eng := mustStartSealerTest(t, dir, io.Discard)
	if _, err := eng.authr.BootstrapSuperadmin(context.Background(), demoEmail, demoPassword); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	powerCut(t, dir)
	cutShort := filepath.Join(dir, dr.EventingSecretKeyFile)
	if err := os.WriteFile(cutShort, []byte("dGhpcyBpcyBub3QgYSB3aG9sZSBr"), 0o600); err != nil {
		t.Fatal(err)
	}

	var log bytes.Buffer
	eng = mustStartSealerTest(t, dir, &log)
	for purpose, present := range sealersOf(t, eng) {
		if !present {
			t.Errorf("the %s sealer is off after the start:\n%s", purpose, log.String())
		}
	}
	for _, name := range sealerKeyFilesForTest {
		path := filepath.Join(dir, name)
		if _, err := readAEADKeyFile(path); err != nil {
			t.Errorf("%s after the start: %v", name, err)
		}
	}
	aside, _ := filepath.Glob(cutShort + ".unusable-*")
	if len(aside) != 1 {
		t.Fatalf("the cut-short key file was not kept aside: %v", aside)
	}
	if b, _ := os.ReadFile(aside[0]); string(b) != "dGhpcyBpcyBub3QgYSB3aG9sZSBr" {
		t.Fatalf("the file kept aside holds %q", b)
	}
	if !strings.Contains(log.String(), "nothing was sealed under it: a new key took its place") {
		t.Fatalf("the start did not say it replaced the keys:\n%s", log.String())
	}
	h := eng.api.Handler()
	if code, _, raw := doDemoViewJSON(t, h, http.MethodPut, "/v1/console/secrets", consoleLogin(t, h), "",
		map[string]any{"name": "lab/after", "value": "stored under the new key"}); code != http.StatusOK {
		t.Fatalf("store a secret under the new key = %d %s", code, raw)
	}
}

// (b) The lab's cut: a secret was stored, then the keys were emptied. The next start makes no
// key over it, keeps the file as it is, leaves the secret store off and starts the rest; the
// log, the API's refusal, the console's key list and doctor say what is lost and the one command
// that starts over. Removing the empty files (the advice before the fix) does not stop the server
// either, and no later start makes a key over the lost one; reset-store then starts over, and its
// output is its own.
func TestStartKeepsALostSealerKeyAndSaysWhatIsLost(t *testing.T) {
	dir := firstStartWithASecret(t)
	powerCut(t, dir)
	keyPath := filepath.Join(dir, dr.SecretStoreKeyFile)

	var log bytes.Buffer
	eng := mustStartSealerTest(t, dir, &log)
	if eng.secretStore.SealerWired() {
		t.Fatal("a secret store sealer was built over a lost key")
	}
	if got := sizeOf(t, keyPath); got != 0 {
		t.Fatalf("the empty key file was written over: %d bytes", got)
	}
	for _, want := range []string{
		keyPath + " is empty, and 1 stored secret(s) sealed under it cannot be opened any more",
		"olivares keys reset-store --data-dir " + dir + " --confirm-lost-key",
	} {
		if !strings.Contains(log.String(), want) {
			t.Fatalf("the log does not say %q:\n%s", want, log.String())
		}
	}
	// The other keys held nothing: they were replaced.
	if p := sealersOf(t, eng); !p["totp"] || !p["sso"] || !p["eventing"] {
		t.Fatalf("a key with nothing sealed under it was not replaced (%v):\n%s", p, log.String())
	}
	h := eng.api.Handler()
	token := consoleLogin(t, h)
	code, list, raw := doDemoViewJSON(t, h, http.MethodGet, "/v1/console/secrets", token, "", nil)
	if code != http.StatusOK || list["sealer_available"] != false || !strings.Contains(raw, "lab/power-cut") ||
		list["sealer_remedy_key"] != "secret_store_key_lost" || !strings.Contains(fmt.Sprint(list["sealer_remedy"]), "olivares doctor") {
		t.Fatalf("list after the cut, which must say why nothing can be stored = %d %s", code, raw)
	}
	code, body, raw := doDemoViewJSON(t, h, http.MethodPut, "/v1/console/secrets", token, "",
		map[string]any{"name": "lab/new", "value": "refused"})
	e, _ := body["error"].(map[string]any)
	if code != http.StatusServiceUnavailable || e["code"] != "secret_store_unavailable" || e["remedy_key"] != auth.SecretStoreKeyLost ||
		!strings.Contains(e["remedy"].(string), "olivares doctor") {
		t.Fatalf("a write after the cut = %d %s", code, raw)
	}
	code, _, raw = doDemoViewJSON(t, h, http.MethodGet, "/v1/console/keys", token, "", nil)
	if code != http.StatusOK || !strings.Contains(raw, `"purpose":"secret-store","source":"file","present":false,"lost":true,"lost_sealed":1,"recover":"olivares keys reset-store`) ||
		!strings.Contains(raw, `"purpose":"totp","source":"file","present":true}`) {
		t.Fatalf("the console's key list = %d %s", code, raw)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	none := func(string) string { return "" }
	if c := doctorSealerKeys(context.Background(), doctorOptions{dataDir: dir}, none); c.Status != "fail" ||
		!strings.Contains(c.Detail, "1 stored secret(s)") || !strings.Contains(c.Remediation, "olivares keys reset-store") {
		t.Fatalf("doctor = %+v", c)
	}
	if c := doctorSecretStoreKey(context.Background(), dir, "", "", none); c.Status == "fail" || !strings.Contains(c.Remediation, "sealer-keys") {
		t.Fatalf("the store key check does not point at the sealer-keys one: %+v", c)
	}

	// The advice before the fix: remove the empty files and start again.
	for _, name := range sealerKeyFilesForTest {
		_ = os.Remove(filepath.Join(dir, name))
	}
	for range 2 {
		log.Reset()
		eng, err := startSealerTest(t, dir, &log)
		if err != nil {
			t.Fatalf("the start after the empty files were removed refused: %v", err)
		}
		present := eng.secretStore.SealerWired()
		_ = eng.Close()
		if present {
			t.Fatal("a start made a store key over the lost one")
		}
		if _, err := os.Lstat(keyPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("a start wrote %s over the lost key: %v", keyPath, err)
		}
		if _, err := os.Lstat(keyPath + lostKeyMarkerExt); err != nil {
			t.Fatalf("the start did not record that the key is lost: %v", err)
		}
	}
	if _, err := loadOrCreateAEADKey(keyPath); err == nil || !strings.Contains(err.Error(), "olivares keys reset-store") {
		t.Fatalf("this process may mint over the lost key: %v", err)
	}
	// Another process knows only the marker on the disk.
	lostSealerKeys.Delete(keyPath)
	if _, err := loadOrCreateAEADKey(keyPath); err == nil || !strings.HasPrefix(err.Error(), "secret-store: ") ||
		!strings.Contains(err.Error(), "olivares keys reset-store --data-dir "+dir) {
		t.Fatalf("another process may mint over the lost key, or is not told the way out: %v", err)
	}

	// The one step: reset-store, then start. Its output is its own (the issue's (c)).
	prev, prevLog := cliProcess, slog.Default()
	t.Cleanup(func() { cliProcess = prev; slog.SetDefault(prevLog) })
	cliProcess = true
	t.Setenv(envLogLevel, "")
	stderr := captureStderr(t, func() {
		out, err := runCLI(t, "keys", "reset-store", "--data-dir", dir, "--confirm-lost-key", "--actor", "ops-oncall", "--reason", "power cut")
		if err != nil || !strings.Contains(out, "Removed 1 stored secret(s)") || strings.Contains(out, "level=") {
			t.Fatalf("reset-store: %v\n%s", err, out)
		}
	})
	if strings.Contains(stderr, "level=") || strings.Contains(stderr, "INSECURE") {
		t.Fatalf("reset-store printed the engine's log:\n%s", stderr)
	}
	cliProcess = false
	slog.SetDefault(prevLog)
	eng = mustStartSealerTest(t, dir, io.Discard)
	if !eng.secretStore.SealerWired() {
		t.Fatal("no secret store sealer after reset-store")
	}
	h = eng.api.Handler()
	if code, _, raw := doDemoViewJSON(t, h, http.MethodPut, "/v1/console/secrets", consoleLogin(t, h), "",
		map[string]any{"name": "lab/power-cut", "value": "entered again"}); code != http.StatusOK {
		t.Fatalf("store the secret again = %d %s", code, raw)
	}
	if _, err := os.Lstat(keyPath + lostKeyMarkerExt); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the record of the lost key outlived reset-store: %v", err)
	}
}

// On a store other nodes may use, the way out names their key first: starting over would discard
// what they still open.
func TestTheWayOutOfASharedStoreNamesTheOtherNodesFirst(t *testing.T) {
	spec, _ := sealerKeySpecFor("totp")
	f := sealerKeyFinding{spec: spec, path: "/data/" + spec.file, state: keyFileMissing, sealed: 2, lost: true}
	alone := f.sentence("/data")
	f.shared = true
	shared := f.sentence("/data")
	if strings.Contains(alone, "another node") || !strings.Contains(alone, "olivares keys reset-sealer --key totp") {
		t.Fatalf("a single server's way out: %s", alone)
	}
	node, reset := strings.Index(shared, "set "+spec.env), strings.Index(shared, "olivares keys reset-sealer --key totp")
	if node < 0 || reset < node {
		t.Fatalf("a shared store's way out must name the other nodes' key before the reset: %s", shared)
	}
}

// A start on the state the way out of 1.0.5 left (the empty files removed, then new keys made
// over the lost ones) refuses as before, and its refusal now names the command that starts over.
func TestTheStoreKeyRefusalNamesResetStore(t *testing.T) {
	dir := firstStartWithASecret(t)
	keyPath := filepath.Join(dir, dr.SecretStoreKeyFile)
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	key[0] = 1
	if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(key)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	eng, err := startSealerTest(t, dir, io.Discard)
	if err == nil {
		_ = eng.Close()
		t.Fatal("serve started with a key that is not the store's")
	}
	if !strings.Contains(err.Error(), "olivares keys reset-store --data-dir "+dir+" --confirm-lost-key") {
		t.Fatalf("the refusal does not name reset-store: %v", err)
	}
}

// reset-sealer starts the TOTP key over: the enrollments nothing can verify are removed, so
// their people sign in with their password and enroll again; the key is whole and the sealer
// is back at the next start. It changes nothing while the key is whole.
func TestResetSealerStartsTheTOTPKeyOver(t *testing.T) {
	dir := seededAuditDataDir(t)
	eng := mustStartSealerTest(t, dir, io.Discard)
	admin, err := eng.authr.BootstrapSuperadmin(context.Background(), demoEmail, demoPassword)
	if err != nil {
		t.Fatal(err)
	}
	now := (model.SystemClock{}).Now()
	if err := eng.store.AuthMutate(context.Background(), func(as store.AuthScope) error {
		if _, err := as.TOTPCredentials().Create(context.Background(), model.TOTPCredential{AccountID: admin.ID, SeedSealed: "v1:sealed-under-the-lost-key", Algorithm: "SHA1", Digits: 6, Period: 30, ConfirmedAt: &now}); err != nil {
			return err
		}
		_, err := as.TOTPRecoveryCodes().Create(context.Background(), model.TOTPRecoveryCode{AccountID: admin.ID, CodeHash: []byte("recovery-code-fixture")})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	totpKey := filepath.Join(dir, dr.TOTPSeedKeyFile)
	if err := os.Truncate(totpKey, 0); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	eng = mustStartSealerTest(t, dir, &log)
	// The administrator cannot sign in to read the console now: their second factor cannot be verified.
	if !strings.Contains(log.String(), "totp: seed sealer unavailable") || !strings.Contains(log.String(), "1 authenticator app enrollment(s) sealed under it cannot be opened") ||
		!strings.Contains(log.String(), "olivares keys reset-sealer --key totp") {
		t.Fatalf("the start over a lost TOTP key:\n%s", log.String())
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	out, err := runCLI(t, "keys", "reset-sealer", "--key", "totp", "--data-dir", dir, "--confirm-lost-key", "--actor", "ops-oncall", "--reason", "power cut")
	if err != nil || !strings.Contains(out, "Removed the authenticator app enrollment of 1 account(s)") || !strings.Contains(out, auth.SealerKeyResetAction) {
		t.Fatalf("reset-sealer: %v\n%s", err, out)
	}
	if _, err := readAEADKeyFile(totpKey); err != nil {
		t.Fatalf("the new TOTP key: %v", err)
	}
	eng = mustStartSealerTest(t, dir, io.Discard)
	if !sealersOf(t, eng)["totp"] {
		t.Fatal("no TOTP sealer after reset-sealer")
	}
	if n, err := auth.SealedTOTPFactors(context.Background(), eng.store); err != nil || n != 0 {
		t.Fatalf("enrollments left after reset-sealer: %d, %v", n, err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	out, err = runCLI(t, "keys", "reset-sealer", "--key", "totp", "--data-dir", dir, "--confirm-lost-key", "--actor", "ops-oncall", "--reason", "again")
	if exitcode.From(err) != exitcode.Conflict || !strings.Contains(err.Error(), "holds a whole key") {
		t.Fatalf("reset-sealer over a whole key: %v\n%s", err, out)
	}
}

// Each sealer names itself in its errors: through 1.0.5 all four said `eventing:`.
func TestSealerKeyErrorsNameTheirComponent(t *testing.T) {
	dir := t.TempDir()
	for _, name := range sealerKeyFilesForTest {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	none := func(string) string { return "" }
	_, storeErr := newSecretSealer(dir, none)
	_, ssoErr := newFederationSealer(dir, none)
	_, totpErr := newTOTPSeedSealer(dir, none)
	_, eventingErr := newEventingSealer(dir, none)
	for want, err := range map[string]error{"secret-store: ": storeErr, "federation: ": ssoErr, "totp: ": totpErr, "eventing: ": eventingErr} {
		if err == nil || !strings.HasPrefix(err.Error(), want) || !errors.Is(err, errKeyFileNotWhole) {
			t.Errorf("want an error starting %q, got %v", want, err)
		}
	}
}

// The erasure tombstones' key is replaced like a sealer key only while no tombstone was
// written under it.
func TestErasureKeyIsReplacedOnlyWithoutTombstones(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, erasureTombstoneKeyFile)
	if err := os.WriteFile(keyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (&erasureTombstoneLog{dir: dir}).Key(); err != nil {
		t.Fatalf("an empty key with no tombstone: %v", err)
	}
	if _, err := readAEADKeyFile(keyPath); err != nil {
		t.Fatalf("the replaced key: %v", err)
	}
	if err := os.Truncate(keyPath, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, erasureTombstoneFile), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (&erasureTombstoneLog{dir: dir}).Key(); err == nil || !strings.Contains(err.Error(), "holds no whole key") {
		t.Fatalf("an empty key beside tombstones: %v", err)
	}
	if got := sizeOf(t, keyPath); got != 0 {
		t.Fatalf("the key beside tombstones was written over: %d bytes", got)
	}
}

// sealersOf is whether each sealer is on, as the console's key list says; the administrator
// signs in to read it.
func sealersOf(t *testing.T, eng *engine) map[string]bool {
	t.Helper()
	h := eng.api.Handler()
	code, _, raw := doDemoViewJSON(t, h, http.MethodGet, "/v1/console/keys", consoleLogin(t, h), "", nil)
	if code != http.StatusOK {
		t.Fatalf("the console's key list = %d %s", code, raw)
	}
	var list struct {
		Keys []struct {
			Purpose string `json:"purpose"`
			Source  string `json:"source"`
			Present bool   `json:"present"`
		} `json:"keys"`
	}
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, k := range list.Keys {
		if k.Source != "" {
			out[k.Purpose] = k.Present
		}
	}
	if len(out) != 4 {
		t.Fatalf("the console lists %d sealers: %s", len(out), raw)
	}
	return out
}

// captureStderr runs fn with the process's standard error read into the returned string.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	prev := os.Stderr
	os.Stderr = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	defer func() { os.Stderr = prev }()
	fn()
	os.Stderr = prev
	_ = w.Close()
	select {
	case s := <-done:
		return s
	case <-time.After(10 * time.Second):
		t.Fatal("standard error was not closed")
		return ""
	}
}
