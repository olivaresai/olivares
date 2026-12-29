// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// `olivares keys rotate-totp`, as IT and the person with the phone meet it: the names of the
// files, the flags and the record's action are spelled here.
const (
	rotateTOTPKeyFileName     = "totp-seed.key"
	rotateTOTPNextKeyFileName = "totp-seed-next.key"
	rotateTOTPRecordAction    = "keys.sealer.rotate"
)

// totpEstate is an estate whose administrator signs in with an authenticator app.
type totpEstate struct {
	*rotateEstate
	h        *harness
	secret   string // what the authenticator app holds
	lastStep int64  // the last code's step, which the server accepts once
}

const totpEstateEmail, totpEstatePassword = "admin@replay.test", "supersecret-replay"

func onTOTPEstates(t *testing.T, fn func(t *testing.T, e *totpEstate)) {
	t.Helper()
	onRotateStores(t, func(t *testing.T, r *rotateEstate) { fn(t, newTOTPEstate(t, r)) })
}

func newTOTPEstate(t *testing.T, r *rotateEstate) *totpEstate {
	t.Helper()
	e := &totpEstate{rotateEstate: r}
	eng := e.boot(t)
	defer func() { _ = eng.Close() }()
	e.h = administratorHarness(t, eng, e.dir)
	var enroll struct {
		Secret string `json:"secret"`
	}
	if code := e.h.reqInto("POST", "/v1/auth/totp/enrol", e.h.adminToken, "", map[string]any{}, &enroll); code/100 != 2 || enroll.Secret == "" { //nolint:misspell // API route, a user contract
		t.Fatalf("begin the enrollment = %d", code)
	}
	e.lastStep = time.Now().Unix() / 30 // the activation uses this code up
	if code, raw := e.h.req("POST", "/v1/auth/totp/activate", e.h.adminToken, "", map[string]any{"code": totpAt(t, enroll.Secret, e.lastStep)}); code != http.StatusOK {
		t.Fatalf("activate the authenticator app = %d %s", code, raw)
	}
	e.secret = enroll.Secret
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	return e
}

// signsIn starts the engine and signs in with the password and a code of the SAME authenticator app.
func (e *totpEstate) signsIn(t *testing.T, when string) {
	t.Helper()
	eng := e.boot(t)
	defer func() { _ = eng.Close() }()
	e.h.h, e.h.st, e.h.authr = eng.api.Handler(), eng.store, eng.authr
	var login struct {
		MFAToken string `json:"mfa_token"`
	}
	if code := e.h.reqInto("POST", "/v1/auth/login", "", "", map[string]any{"email": totpEstateEmail, "password": totpEstatePassword}, &login); code != http.StatusOK || login.MFAToken == "" {
		t.Fatalf("%s: the password step = %d, want 200 and the question for a code", when, code)
	}
	// The server takes the code of the next step too, so a second sign-in need not wait for it.
	step := max(time.Now().Unix()/30, e.lastStep+1)
	for step > time.Now().Unix()/30+1 {
		time.Sleep(200 * time.Millisecond)
	}
	e.lastStep = step
	var done struct {
		Token string `json:"token"`
	}
	if code := e.h.reqInto("POST", "/v1/auth/totp/challenge", "", "", map[string]any{"mfa_token": login.MFAToken, "code": totpAt(t, e.secret, step)}, &done); code != http.StatusOK || done.Token == "" {
		t.Fatalf("%s: the code of the same authenticator app = %d, want 200 and a session", when, code)
	}
}

// sealedSeeds is every enrollment as the store keeps it.
func (e *totpEstate) sealedSeeds(t *testing.T) []model.TOTPCredential {
	t.Helper()
	eng := e.boot(t)
	defer func() { _ = eng.Close() }()
	var rows []model.TOTPCredential
	if err := eng.store.AuthView(context.Background(), func(as store.AuthScope) error {
		var err error
		rows, _, err = as.TOTPCredentials().List(context.Background(), model.Query{Limit: 100})
		return err
	}); err != nil || len(rows) == 0 {
		t.Fatalf("read the enrollments: %d, %v", len(rows), err)
	}
	return rows
}

// opensWith reports whether keyFile opens every enrollment of rows, and fails when it opens some only.
func (e *totpEstate) opensWith(t *testing.T, rows []model.TOTPCredential, keyFile []byte) bool {
	t.Helper()
	sealer, err := newTOTPSeedSealer(t.TempDir(), func(string) string { return string(keyFile) })
	if err != nil {
		t.Fatal(err)
	}
	opened := 0
	for _, row := range rows {
		if _, err := sealer.Open(context.Background(), model.SystemTenantID, row.SeedSealed); err == nil {
			opened++
		}
	}
	if opened != 0 && opened != len(rows) {
		t.Fatalf("a key opens %d of %d enrollments", opened, len(rows))
	}
	return opened > 0
}

// rotations are the record's entries of a rotation of this key, with their meta.
func (e *totpEstate) rotations(t *testing.T) []model.AuditEvent {
	t.Helper()
	eng := e.boot(t)
	defer func() { _ = eng.Close() }()
	return sealerRotations(t, eng, "totp")
}

func sealerRotations(t *testing.T, eng *engine, key string) []model.AuditEvent {
	t.Helper()
	var events []model.AuditEvent
	if err := eng.store.AuthView(context.Background(), func(as store.AuthScope) error {
		walker, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("the record does not give its stored meta")
		}
		return walker.WalkCanonical(context.Background(), 1, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action != rotateTOTPRecordAction {
				return nil
			}
			if err := json.Unmarshal([]byte(meta), &ev.Meta); err != nil {
				return err
			}
			if ev.Meta["key"] == key {
				events = append(events, ev)
			}
			return nil
		})
	}); err != nil {
		t.Fatalf("read the record: %v", err)
	}
	return events
}

func (e *totpEstate) args(*testing.T) []string {
	return []string{"keys", "rotate-totp", "--data-dir", e.dir, "--actor", "ops-oncall", "--reason", "the key may have been read"}
}

// After the rotation the person signs in with the authenticator app they had, the old key opens
// nothing, and the record says who did it and why, with no key in it or in the output.
func TestTOTPKeyRotationKeepsEveryAuthenticatorApp(t *testing.T) {
	onTOTPEstates(t, func(t *testing.T, e *totpEstate) {
		e.signsIn(t, "before the rotation")
		oldKey, before := e.keyFile(t, rotateTOTPKeyFileName), e.sealedSeeds(t)
		if !e.opensWith(t, before, oldKey) {
			t.Fatal("the key in effect does not open the enrollments: this test would prove nothing")
		}
		out, err := runRotateStore(t, e.args(t)...)
		if err != nil {
			t.Fatalf("rotate-totp: %v\n%s", err, out)
		}
		newKey, after := e.keyFile(t, rotateTOTPKeyFileName), e.sealedSeeds(t)
		if bytes.Equal(newKey, oldKey) || e.hasFile(rotateTOTPNextKeyFileName) {
			t.Fatal("the key file was not replaced, or the next key was left beside it")
		}
		if info, err := os.Stat(filepath.Join(e.dir, rotateTOTPKeyFileName)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("the new key file: %v, %v, want mode 0600", info.Mode(), err)
		}
		if e.opensWith(t, after, oldKey) || !e.opensWith(t, after, newKey) {
			t.Fatal("the enrollments do not open with the new key only")
		}
		if after[0].SeedHint == before[0].SeedHint || len(after[0].SeedHint) != len(before[0].SeedHint) {
			t.Errorf("the seed's hint %q was not computed again under the new key (%q before)", after[0].SeedHint, before[0].SeedHint)
		}
		e.signsIn(t, "after the rotation")

		for _, want := range []string{"1 enrollment(s) were sealed again", "restoring it brings that key back", "take a new backup"} {
			if !strings.Contains(out, want) {
				t.Errorf("the output does not say %q:\n%s", want, out)
			}
		}
		entries := e.rotations(t)
		if len(entries) != 1 {
			t.Fatalf("the record holds %d entries of the rotation, want one", len(entries))
		}
		meta, _ := json.Marshal(entries[0].Meta)
		if entries[0].Actor != "local:cli:keys:ops-oncall" || !strings.Contains(string(meta), "the key may have been read") {
			t.Errorf("the entry does not say who and why: %s %s", entries[0].Actor, meta)
		}
		for _, key := range [][]byte{oldKey, newKey} {
			for _, form := range rotateKeyForms(t, key) {
				if bytes.Contains([]byte(out), form) || bytes.Contains(meta, form) {
					t.Error("the output or the record holds a key")
				}
			}
		}
		e.recordVerifies(t)
	})
}

// TestRotateTOTPChildProcess is the process an interruption test ends. Alone it skips.
func TestRotateTOTPChildProcess(t *testing.T) {
	stopAt, ready := os.Getenv(rotateStoreChildStopAtEnv), os.Getenv(rotateStoreChildReadyEnv)
	if stopAt == "" || ready == "" {
		t.Skip("the process an interruption test ends")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv(rotateStoreChildArgsEnv)), &args); err != nil {
		t.Fatal(err)
	}
	rotateTOTPStep = func(step string) {
		if step == stopAt {
			if err := os.WriteFile(ready, nil, 0o600); err != nil {
				t.Error(err)
			}
			select {} // the parent ends this process here
		}
	}
	out, err := runRotateStore(t, args...)
	t.Fatalf("the rotation ended before %s: %v\n%s", stopAt, err, out)
}

// A run that is cut anywhere leaves a server that starts, on which the person signs in with the
// authenticator app they had. The start keeps the key that opens the enrollments and removes the
// other, and a backup taken before that start is refused.
func TestInterruptedTOTPKeyRotationIsSettledByTheNextStart(t *testing.T) {
	for _, tc := range []struct {
		at               string
		sealed, switched bool
	}{
		{at: "next-key-written"},
		{at: "before-the-commit"},
		{at: "sealed-again", sealed: true},
		{at: "key-written", sealed: true, switched: true},
		{at: "key-switched", sealed: true, switched: true},
	} {
		t.Run(tc.at, func(t *testing.T) {
			onTOTPEstates(t, func(t *testing.T, e *totpEstate) {
				oldKey := e.keyFile(t, rotateTOTPKeyFileName)
				stopChildTestAt(t, "TestRotateTOTPChildProcess", tc.at, e.args(t)...)
				var nextKey []byte
				if !tc.switched {
					nextKey = e.keyFile(t, rotateTOTPNextKeyFileName)
					if !bytes.Equal(e.keyFile(t, rotateTOTPKeyFileName), oldKey) {
						t.Fatal("the old key was replaced before the new one was in effect")
					}
					if err := refuseBackupBesideTOTPKeyRotation(e.dir); err == nil {
						t.Error("a backup is taken beside an interrupted rotation")
					}
				} else {
					nextKey = e.keyFile(t, rotateTOTPKeyFileName)
				}

				e.signsIn(t, "at the start after the cut")
				if e.hasFile(rotateTOTPNextKeyFileName) {
					t.Error("the start left the next key there")
				}
				want := oldKey
				if tc.sealed {
					want = nextKey
				}
				if !bytes.Equal(e.keyFile(t, rotateTOTPKeyFileName), want) {
					t.Error("the start did not keep the key that opens the enrollments")
				}
				if err := refuseBackupBesideTOTPKeyRotation(e.dir); err != nil {
					t.Errorf("a backup after the start: %v", err)
				}
				committed := 0
				if tc.sealed {
					committed = 1
				}
				if n := len(e.rotations(t)); n != committed {
					t.Errorf("the record holds %d entries, want %d", n, committed)
				}
				e.recordVerifies(t)
			})
		})
	}
}

// The command run again, in place of a start, says what the cut run did: it finishes it, or
// begins again.
func TestInterruptedTOTPKeyRotationIsSettledByTheCommand(t *testing.T) {
	for at, want := range map[string]string{
		"sealed-again":      "There is nothing left to do for it",
		"key-written":       "There is nothing left to do for it",
		"before-the-commit": "1 enrollment(s) were sealed again",
	} {
		t.Run(at, func(t *testing.T) {
			onTOTPEstates(t, func(t *testing.T, e *totpEstate) {
				oldKey := e.keyFile(t, rotateTOTPKeyFileName)
				stopChildTestAt(t, "TestRotateTOTPChildProcess", at, e.args(t)...)
				out, err := runRotateStore(t, e.args(t)...)
				if err != nil || !strings.Contains(out, want) {
					t.Fatalf("the command run again: %v, want %q\n%s", err, want, out)
				}
				if bytes.Equal(e.keyFile(t, rotateTOTPKeyFileName), oldKey) || e.hasFile(rotateTOTPNextKeyFileName) {
					t.Error("the rotation did not end")
				}
				e.signsIn(t, "after the command")
				if n := len(e.rotations(t)); n != 1 {
					t.Errorf("the record holds %d entries, want one", n)
				}
			})
		})
	}
}

// Every other start: with no next key there is nothing to settle, and the start reads no
// enrollment, waits for no lock and changes no file. A start that only reads leaves an
// interrupted rotation as it is.
func TestAStartWithNoInterruptedTOTPKeyRotationDoesNothing(t *testing.T) {
	dir := t.TempDir()
	key := bytes.Repeat([]byte{7}, 32)
	if err := createAEADKeyFile(filepath.Join(dir, rotateTOTPKeyFileName), key); err != nil {
		t.Fatal(err)
	}
	files := func() string {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var all strings.Builder
		for _, entry := range entries {
			info, err := entry.Info()
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			all.WriteString(entry.Name() + " " + info.Mode().String() + " " + info.ModTime().String() + " " + base64.StdEncoding.EncodeToString(raw) + "\n")
		}
		return all.String()
	}
	defer secure.LockDir(dir)() // a start that asked for it would wait ten seconds
	settle := func(cfg bootConfig) {
		t.Helper()
		var log bytes.Buffer
		cfg.DataDir = dir
		before, began := files(), time.Now()
		// No store: a read of one would end the test.
		(&bootState{cfg: cfg, log: slog.New(slog.NewTextHandler(&log, nil))}).settleTOTPKeyRotation(context.Background())
		if took := time.Since(began); took > 5*time.Second {
			t.Errorf("the start waited %s", took)
		}
		if after := files(); after != before {
			t.Errorf("the start changed the data directory:\n%s\nbefore:\n%s", after, before)
		}
		if log.Len() > 0 {
			t.Errorf("the start says %q", log.String())
		}
	}
	settle(bootConfig{ServeMode: true})
	settle(bootConfig{})
	if err := createAEADKeyFile(filepath.Join(dir, rotateTOTPNextKeyFileName), bytes.Repeat([]byte{8}, 32)); err != nil {
		t.Fatal(err)
	}
	settle(bootConfig{ReadOnly: true})
	settle(bootConfig{DRVerify: true})
}

// An enrollment that the key in effect does not open would be lost to the rotation, so nothing is
// changed and the refusal names the account and what to do.
func TestTOTPKeyRotationWithAnEnrollmentNoKeyOpensChangesNothing(t *testing.T) {
	onTOTPEstates(t, func(t *testing.T, e *totpEstate) {
		oldKey := e.keyFile(t, rotateTOTPKeyFileName)
		eng := e.boot(t)
		e.h.h, e.h.st, e.h.authr = eng.api.Handler(), eng.store, eng.authr
		var other struct {
			ID string `json:"id"`
		}
		if code := e.h.reqInto("POST", "/v1/users", e.h.adminToken, "", map[string]any{
			"email": "other@replay.test", "password": strings.Repeat("s", 16), "tenant": e.h.createOrg("Phones", "phones"), "role": "viewer",
		}, &other); code != http.StatusCreated {
			t.Fatalf("create another person = %d", code)
		}
		now := (model.SystemClock{}).Now()
		if err := eng.store.AuthMutate(context.Background(), func(as store.AuthScope) error {
			_, err := as.TOTPCredentials().Create(context.Background(), model.TOTPCredential{AccountID: model.ID(other.ID),
				SeedSealed: "v1:sealed-under-another-key", Algorithm: "SHA1", Digits: 6, Period: 30, ConfirmedAt: &now})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := eng.Close(); err != nil {
			t.Fatal(err)
		}
		out, err := runRotateStore(t, e.args(t)...)
		if exitcode.From(err) != exitcode.Conflict || !strings.Contains(err.Error(), other.ID) || !strings.Contains(err.Error(), "olivares users totp-reset") {
			t.Fatalf("rotate-totp over an enrollment no key opens = %v\n%s", err, out)
		}
		if !bytes.Equal(e.keyFile(t, rotateTOTPKeyFileName), oldKey) || e.hasFile(rotateTOTPNextKeyFileName) {
			t.Error("the refused rotation changed the key files")
		}
		if n := len(e.rotations(t)); n != 0 {
			t.Errorf("the record holds %d entries of a rotation that did not happen", n)
		}
		e.signsIn(t, "after the refusal")
	})
}

// A key that comes from the variable is IT's to change: the first run writes the new key to the
// file it is given and seals nothing, the second seals the enrollments again once IT confirms, and
// the person signs in with the authenticator app they had when the variable holds that key.
func TestTOTPKeyRotationWithTheKeyInTheEnvironmentWaitsForIT(t *testing.T) {
	onTOTPEstates(t, func(t *testing.T, e *totpEstate) {
		if out, err := runRotateStore(t, append(e.args(t), "--next-key-file", "x")...); exitcode.From(err) != exitcode.Usage {
			t.Fatalf("--next-key-file with a key file = %v\n%s", err, out)
		}
		oldKey := e.keyFile(t, rotateTOTPKeyFileName)
		t.Setenv(totpSeedKeyEnv, strings.TrimSpace(string(oldKey)))
		if out, err := runRotateStore(t, e.args(t)...); exitcode.From(err) != exitcode.Usage || !strings.Contains(err.Error(), totpSeedKeyEnv) {
			t.Fatalf("without --next-key-file = %v\n%s", err, out)
		}
		next := filepath.Join(t.TempDir(), "next.key")
		args := append(e.args(t), "--next-key-file", next)
		out, err := runRotateStore(t, args...)
		if err != nil || !strings.Contains(out, "No enrollment was sealed again") {
			t.Fatalf("the first run = %v\n%s", err, out)
		}
		newKey, err := os.ReadFile(next)
		if err != nil || bytes.Contains([]byte(out), bytes.TrimSpace(newKey)) {
			t.Fatalf("the new key: %v, or it is in the output", err)
		}
		e.signsIn(t, "before IT confirms")
		if out, err = runRotateStore(t, append(args, "--"+rotateStoreConfirmNodesFlag)...); err != nil || !strings.Contains(out, "1 enrollment(s) are sealed with the key in") {
			t.Fatalf("the confirmed run = %v\n%s", err, out)
		}
		t.Setenv(totpSeedKeyEnv, strings.TrimSpace(string(newKey)))
		e.signsIn(t, "with the new key in the variable")
		if n := len(e.rotations(t)); n != 1 {
			t.Errorf("the record holds %d entries, want one", n)
		}
	})
}
