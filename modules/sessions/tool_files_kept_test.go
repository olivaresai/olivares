// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A value handed to a session is masked out of its tool's files with the very value it was given:
// at its end, at the start after a crash and in a backup, whatever became of the server's
// environment or the store since. Its launch keeps it sealed in its run's own account
// (tool_files_kept.go) for as long as something of the run is still to be masked, and no longer.

// keptSealer seals as the secret store's sealer does: AES-GCM under one key, bound to the scope.
type keptSealer struct{ aead cipher.AEAD }

func newKeptSealer(t *testing.T) *keptSealer {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	return &keptSealer{aead: aead}
}

func (s *keptSealer) Seal(_ context.Context, scope model.TenantID, plaintext []byte) (string, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(append(nonce, s.aead.Seal(nil, nonce, plaintext, []byte(scope))...)), nil
}

func (s *keptSealer) Open(_ context.Context, scope model.TenantID, sealed string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil || len(raw) < s.aead.NonceSize() {
		return nil, errors.New("malformed")
	}
	return s.aead.Open(nil, raw[:s.aead.NonceSize()], raw[s.aead.NonceSize():], []byte(scope))
}

// withKeptSealer gives the engine the secret store's sealer, as the composition does.
func withKeptSealer(s auth.SecretSealer) Option {
	return func(m *Module) { m.rt.MaskSealer = s }
}

// keptLog is every line the engine logged, to show what it never holds.
type keptLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *keptLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *keptLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// newKeptFixture is an engine with the store's sealer that keeps its runs' accounts in a data
// directory of its own, and what it logs.
func newKeptFixture(t *testing.T, opts ...Option) (*sessionValueFixture, *keptLog) {
	t.Helper()
	logged := &keptLog{}
	log := slog.New(slog.NewTextHandler(logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := []Option{WithCredentialDataDir(data), withKeptSealer(newKeptSealer(t))}
	f := newSessionValueFixture(t, append(base, opts...)...)
	f.m.log = log
	return f, logged
}

// account is the account in run's directory, and its raw bytes; ok is false when there is none.
func (f *sessionValueFixture) account(t *testing.T, run string) (toolFilesManifest, []byte, bool) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.m.runFileRoots()[0], run, toolFilesManifestName))
	if errors.Is(err, os.ErrNotExist) {
		return toolFilesManifest{}, nil, false
	}
	if err != nil {
		t.Fatal(err)
	}
	var left toolFilesManifest
	if err := json.Unmarshal(raw, &left); err != nil {
		t.Fatalf("the run's account cannot be read: %v", err)
	}
	return left, raw, true
}

// crashAndStartAgain is an engine that died with run's session still running, and the next start's
// sweep of what it left.
func (f *sessionValueFixture) crashAndStartAgain(t *testing.T) {
	t.Helper()
	release := confine.UseChildTempRoot(filepath.Join(t.TempDir(), "tool-tmp"))
	t.Cleanup(release)
	sweptRunRoots.Delete(f.m.runFileRoots()[0])
	f.m.sweepRunFiles()
}

// refuseInClear fails when raw holds value as it is, or in base64.
func refuseInClear(t *testing.T, what string, raw []byte, values ...string) {
	t.Helper()
	for _, value := range values {
		for _, form := range []string{value, base64.StdEncoding.EncodeToString([]byte(value))} {
			if bytes.Contains(raw, []byte(form)) {
				t.Fatalf("%s holds a value a session was handed", what)
			}
		}
	}
}

const (
	// rotatedForwarded is the server's value of the forwarded variable after the crash.
	rotatedForwarded = "rotated-value-of-the-server-77aa0b1c"
	// rotatedStoredValue is the stored secret's value after the crash.
	rotatedStoredValue = "rotated-stored-value-of-the-server-88bb1c2d"
)

// THE DEFECT (B4). An engine dies while a session it handed a value runs; before it starts
// again, the value changes: an administrator changes or removes the server's variable, or rotates
// the stored secret. The next start masks the tool's files of the value the session was given,
// lists nothing it has masked, and never masks the value the server holds now, which the session
// never had.
func TestAStartAfterACrashMasksTheValueTheSessionWasGiven(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		for _, c := range []struct {
			name   string
			with   func(*CreateRunParams)
			value  string
			change func(t *testing.T, f *sessionValueFixture)
			now    string
		}{
			{"a forwarded variable changed since", forwardVariable, forwardedCanary, func(t *testing.T, _ *sessionValueFixture) {
				t.Setenv("SESSION_VALUE_TEST_REGION", rotatedForwarded)
			}, rotatedForwarded},
			{"a forwarded variable removed since", forwardVariable, forwardedCanary, func(t *testing.T, _ *sessionValueFixture) {
				if err := os.Unsetenv("SESSION_VALUE_TEST_REGION"); err != nil {
					t.Fatal(err)
				}
			}, ""},
			{"an attached secret rotated in the store since", attachSecret, secretCanary, func(t *testing.T, f *sessionValueFixture) {
				f.vault.mu.Lock()
				f.vault.values[f.tenant.String()+"|env/github"] = rotatedStoredValue
				f.vault.changed = map[string]time.Time{f.tenant.String() + "|env/github": time.Now()}
				f.vault.mu.Unlock()
			}, rotatedStoredValue},
		} {
			t.Run(c.name, func(t *testing.T) {
				withForwardedValue(t)
				f, logged := newKeptFixture(t)
				actor := "user:" + model.NewID().String()
				run, spec := f.start(t, f.profile.Ref, actor, c.with)
				_, config := homeOf(t, spec)
				transcript := filepath.Join(config, "projects", "-work", "a.jsonl")
				writeToolRecord(t, transcript, c.value)
				left, raw, ok := f.account(t, run)
				if !ok || left.Sealed == "" {
					t.Fatalf("the launch kept no sealed value in its run's account: %s", raw)
				}
				refuseInClear(t, "the run's account", raw, c.value)

				c.change(t, f)
				var untouched string
				if c.now != "" {
					// A file that holds the value the server has now: the session never had it.
					untouched = filepath.Join(config, "projects", "-work", "now.jsonl")
					writeToolRecord(t, untouched, c.now)
				}
				f.crashAndStartAgain(t)

				refuseHeld(t, "after the start that followed the crash", c.value, transcript)
				if untouched != "" {
					if got, err := os.ReadFile(untouched); err != nil || !bytes.Contains(got, []byte(c.now)) {
						t.Fatalf("a value the session never had was masked (%v)", err)
					}
				}
				if listed, err := UnprovenToolFiles(f.m.engineDataDir()); err != nil || len(listed) != 0 {
					t.Fatalf("listed %+v (%v); want nothing: every file was masked of the value the session had", listed, err)
				}
				if _, err := os.Stat(filepath.Join(f.m.runFileRoots()[0], run)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("the run's directory, its sealed values with it, is still there (%v)", err)
				}
				refuseInClear(t, "the engine's log", []byte(logged.String()), c.value)
				if strings.Contains(logged.String(), left.Sealed) {
					t.Fatal("the engine's log holds the sealed values")
				}
			})
		}
	})
}

// An account an engine before this version left keeps no value: the forwarded variable's value
// cannot be known again, so nothing is masked with the value the server holds now (the session may
// never have had it), and the tool's files are listed. A stored secret is opened again only when
// the store proves it unchanged since the launch.
func TestAnAccountThatKeptNoValueIsNeverMaskedWithTheServersValueNow(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		for _, c := range []struct {
			name    string
			account func(tenant model.TenantID, run, config string) toolFilesManifest
			value   string
			rotate  bool
			masked  bool
		}{
			{"a forwarded variable", func(tenant model.TenantID, run, config string) toolFilesManifest {
				return toolFilesManifest{Tenant: tenant.String(), Run: run, Roots: []string{config}, Since: time.Now().Add(-time.Minute),
					Forwarded: []string{"SESSION_VALUE_TEST_REGION"}}
			}, forwardedCanary, false, false},
			{"an attached secret the store proves unchanged", func(tenant model.TenantID, run, config string) toolFilesManifest {
				return toolFilesManifest{Tenant: tenant.String(), Run: run, Roots: []string{config}, Since: time.Now().Add(-time.Minute),
					Secrets: []string{"env/github"}}
			}, secretCanary, false, true},
			{"an attached secret rotated since", func(tenant model.TenantID, run, config string) toolFilesManifest {
				return toolFilesManifest{Tenant: tenant.String(), Run: run, Roots: []string{config}, Since: time.Now().Add(-time.Minute),
					Secrets: []string{"env/github"}}
			}, secretCanary, true, false},
		} {
			t.Run(c.name, func(t *testing.T) {
				withForwardedValue(t)
				m, tenant := leftRunHarness(t)
				vault := m.rt.ProviderVault.(*fakeVault)
				data := t.TempDir()
				m.rt.hookDataDir, m.rt.GitReadDataDir = data, data
				release := confine.UseChildTempRoot(filepath.Join(t.TempDir(), "tool-tmp"))
				t.Cleanup(release)
				runRef := string(model.NewID())
				run := filepath.Join(data, "run", runRef)
				config := filepath.Join(t.TempDir(), "profile-homes", "claude", ".claude")
				secrets := c.account(tenant, runRef, config).Secrets
				seedLeftRun(t, m, tenant, runRef, config, filepath.Dir(config), secrets...)
				raw, _ := json.Marshal(c.account(tenant, runRef, config))
				if err := os.MkdirAll(run, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(run, toolFilesManifestName), raw, 0o600); err != nil {
					t.Fatal(err)
				}
				transcript := filepath.Join(config, "projects", "-work", "s.jsonl")
				writeToolRecord(t, transcript, c.value)
				if c.rotate {
					vault.mu.Lock()
					vault.changed = map[string]time.Time{tenant.String() + "|env/github": time.Now()}
					vault.mu.Unlock()
				}

				sweptRunRoots.Delete(filepath.Join(data, "run"))
				m.sweepRunFiles()

				got, err := os.ReadFile(transcript)
				if err != nil {
					t.Fatal(err)
				}
				_, derr := os.Stat(run)
				listed, lerr := UnprovenToolFiles(data)
				if c.masked {
					refuseHeld(t, "after the next start", c.value, transcript)
					if !errors.Is(derr, os.ErrNotExist) || len(listed) != 0 || lerr != nil {
						t.Fatalf("the run's directory = %v, listed %+v (%v); want it gone and nothing listed", derr, listed, lerr)
					}
					return
				}
				if !bytes.Contains(got, []byte(c.value)) || bytes.Contains(got, []byte("****")) {
					t.Fatal("the tool's files were masked with a value the engine cannot prove the session had")
				}
				if derr != nil || lerr != nil || len(listed) == 0 || listed[0].Run != runRef || listed[0].Reason == "" {
					t.Fatalf("the run's directory = %v, listed %+v (%v); want it kept and the tool's files listed with the reason", derr, listed, lerr)
				}
				if strings.Contains(listed[0].Reason, c.value) {
					t.Fatal("the listed reason holds the value")
				}
			})
		}
	})
}

// The sealed copy of what a session was handed exists only while it is needed: its account goes
// with a session's end whose mask is complete; it stays, sealed, while a file of the run is
// listed, and goes once a later mask completes; nothing outside the account holds it.
func TestTheSealedCopyOfASessionsValuesLivesOnlyWhileItIsNeeded(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		t.Run("removed at an end whose mask is complete", func(t *testing.T) {
			withForwardedValue(t)
			f, logged := newKeptFixture(t)
			actor := "user:" + model.NewID().String()
			both := func(p *CreateRunParams) { attachSecret(p); forwardVariable(p) }
			run, spec := f.start(t, f.profile.Ref, actor, both)
			_, config := homeOf(t, spec)
			writeToolRecord(t, filepath.Join(config, "projects", "-work", "a.jsonl"), forwardedCanary)
			left, _, ok := f.account(t, run)
			if !ok || left.Sealed == "" {
				t.Fatal("the launch kept no sealed value")
			}
			f.end(t, run, actor)
			if _, raw, ok := f.account(t, run); ok {
				t.Fatalf("the account, its sealed values with it, outlived a complete mask: %s", raw)
			}
			if strings.Contains(logged.String(), left.Sealed) {
				t.Fatal("the engine's log holds the sealed values")
			}
			refuseInClear(t, "the engine's log", []byte(logged.String()), forwardedCanary, secretCanary)
		})

		t.Run("kept while a file of the run is listed, and removed once a later mask completes", func(t *testing.T) {
			withForwardedValue(t)
			f, logged := newKeptFixture(t)
			prof := f.loginProfile(t, "Sign-in in the home", AuthSourceAccountHome)
			actor := "user:" + model.NewID().String()
			run, spec := f.start(t, prof.Ref, actor, forwardVariable)
			_, config := homeOf(t, spec)
			store := filepath.Join(config, "projects", "-work", "store.db")
			holder := heldStoreWith(t, store, forwardedCanary)
			f.end(t, run, actor)

			left, raw, ok := f.account(t, run)
			if !ok || left.Sealed == "" {
				t.Fatalf("the account went although a file of the run is listed: %s", raw)
			}
			refuseInClear(t, "the kept account", raw, forwardedCanary)
			listed, err := UnprovenToolFiles(f.m.engineDataDir())
			if err != nil || len(listed) == 0 || listed[0].Run != run {
				t.Fatalf("listed %+v (%v); want the held store, under its run", listed, err)
			}
			refuseInClear(t, "the listed reason", []byte(listed[0].Reason), forwardedCanary)
			if strings.Contains(listed[0].Reason, left.Sealed) {
				t.Fatal("the listed reason holds the sealed values")
			}

			// The holder lets go; the next session of the home ends: the run is masked again, with
			// the value its own session was given.
			holder()
			t.Setenv("SESSION_VALUE_TEST_REGION", rotatedForwarded)
			next, _ := f.start(t, prof.Ref, actor, nil)
			f.end(t, next, actor)
			if heldValue(t, store, forwardedCanary) {
				t.Fatal("the store still holds the value once its holder let go and the home's next session ended")
			}
			if listed, err := UnprovenToolFiles(f.m.engineDataDir()); err != nil || len(listed) != 0 {
				t.Fatalf("listed %+v (%v); want nothing once the mask completed", listed, err)
			}
			if _, raw, ok := f.account(t, run); ok {
				t.Fatalf("the account outlived the mask that completed: %s", raw)
			}
			if strings.Contains(logged.String(), left.Sealed) {
				t.Fatal("the engine's log holds the sealed values")
			}
			refuseInClear(t, "the engine's log", []byte(logged.String()), forwardedCanary)
		})

		t.Run("never in a session's answer", func(t *testing.T) {
			withForwardedValue(t)
			f, _ := newKeptFixture(t)
			actor := "user:" + model.NewID().String()
			run, _ := f.start(t, f.profile.Ref, actor, forwardVariable)
			left, _, ok := f.account(t, run)
			if !ok || left.Sealed == "" {
				t.Fatal("the launch kept no sealed value")
			}
			dto, err := f.m.getRun(context.Background(), f.tenant, run)
			if err != nil {
				t.Fatal(err)
			}
			answer, _ := json.Marshal(dto)
			if bytes.Contains(answer, []byte(left.Sealed)) || bytes.Contains(answer, []byte(forwardedCanary)) {
				t.Fatal("the session's answer holds what its launch kept")
			}
			f.end(t, run, actor)
		})

		t.Run("never in an audit line", func(t *testing.T) {
			withForwardedValue(t)
			f, _ := newKeptFixture(t)
			actor := "user:" + model.NewID().String()
			both := func(p *CreateRunParams) { attachSecret(p); forwardVariable(p) }
			run, spec := f.start(t, f.profile.Ref, actor, both)
			_, config := homeOf(t, spec)
			writeToolRecord(t, filepath.Join(config, "projects", "-work", "a.jsonl"), forwardedCanary)
			left, _, ok := f.account(t, run)
			if !ok || left.Sealed == "" {
				t.Fatal("the launch kept no sealed value")
			}
			f.end(t, run, actor)
			ctx := context.Background()
			if _, err := f.m.cleanupRun(ctx, f.tenant, run, actor, string(model.ActorUser)); err != nil {
				t.Fatal(err)
			}
			if _, err := f.m.deleteRunLeaving(ctx, f.tenant, run, actor, string(model.ActorUser)); err != nil {
				t.Fatal(err)
			}
			seen := 0
			if err := f.st.View(ctx, f.tenant, func(sc store.Scope) error {
				walker, ok := sc.Audit().(store.CanonicalWalker)
				if !ok {
					t.Fatal("the store's audit log cannot walk stored metadata")
				}
				return walker.WalkCanonical(ctx, 1, func(e model.AuditEvent, meta string, raw []byte) error {
					seen++
					line := e.Action + " " + meta + " " + string(raw)
					if strings.Contains(line, left.Sealed) {
						t.Fatalf("audit event %s holds the sealed values", e.Action)
					}
					refuseInClear(t, "audit event "+e.Action, []byte(line), forwardedCanary, secretCanary)
					return nil
				})
			}); err != nil {
				t.Fatal(err)
			}
			if seen == 0 {
				t.Fatal("no audit event was recorded to inspect")
			}
		})

		t.Run("an error opening them names neither them nor a value", func(t *testing.T) {
			sealer := newKeptSealer(t)
			sealed, err := sealKeptValues(context.Background(), sealer, "t1", "r1", []string{forwardedCanary})
			if err != nil {
				t.Fatal(err)
			}
			for _, other := range []auth.SecretSealer{newKeptSealer(t), nil} {
				_, err := openKeptValues(context.Background(), other, "t1", "r1", sealed)
				if err == nil || strings.Contains(err.Error(), sealed) || strings.Contains(err.Error(), forwardedCanary) {
					t.Fatalf("opening under another key: %v", err)
				}
			}
			if _, err := openKeptValues(context.Background(), sealer, "t1", "r2", sealed); err == nil {
				t.Fatal("the values a run kept open as another run's")
			}
		})
	})
}

// heldStoreWith makes store a tool's SQLite database in WAL mode whose row holds value, and holds
// it open with a read transaction, as a running tool holds its store. The returned func lets go.
func heldStoreWith(t *testing.T, store, value string) (release func()) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(store), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: store}).EscapedPath()+"?_pragma=busy_timeout(2000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{`PRAGMA journal_mode=WAL`, `PRAGMA wal_autocheckpoint=0`,
		`CREATE TABLE message(id INTEGER PRIMARY KEY, data TEXT NOT NULL)`} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	line, _ := json.Marshal(map[string]string{"text": "the tool printed " + value})
	if _, err := db.Exec(`INSERT INTO message(data) VALUES (?)`, string(line)); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM message`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release = func() {
		once.Do(func() {
			_ = tx.Rollback()
			_ = db.Close()
		})
	}
	t.Cleanup(release)
	return release
}

// heldValue reports whether store, or its write-ahead log, still holds value.
func heldValue(t *testing.T, store, value string) bool {
	t.Helper()
	for _, path := range []string{store, store + "-wal"} {
		raw, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(value)) {
			return true
		}
	}
	return false
}

// Two sessions of one person run in the home their profile keeps the sign-in in, both handed the
// same forwarded variable. The first ends while the second runs: its mask is handed to the second
// (the wall's hand-off), its files are listed with the session to wait for, and its account stays
// with the value sealed. When the second ends, the value is masked out of what both wrote and the
// first's account and listing end. When the engine dies before the second ends, and the server's
// variable changes meanwhile, the next start masks both with the value they were given.
func TestAMaskHandedToAnotherSessionOfTheHomeIsNotLostWithTheEngine(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		for _, crash := range []bool{false, true} {
			name := "the other session ends"
			if crash {
				name = "the engine dies before the other session ends"
			}
			t.Run(name, func(t *testing.T) {
				withForwardedValue(t)
				f, logged := newKeptFixture(t)
				prof := f.loginProfile(t, "Sign-in in the home", AuthSourceAccountHome)
				actor := "user:" + model.NewID().String()
				first, a := f.start(t, prof.Ref, actor, forwardVariable)
				second, b := f.start(t, prof.Ref, actor, forwardVariable)
				homeA, configA := homeOf(t, a)
				if homeB, _ := homeOf(t, b); homeB != homeA {
					t.Fatalf("the two sessions run in %q and %q, want one home", homeA, homeB)
				}
				written := filepath.Join(configA, "projects", "-work", "first.jsonl")
				writeToolRecord(t, written, forwardedCanary)
				kept, _, ok := f.account(t, first)
				if !ok || kept.Sealed == "" {
					t.Fatal("the first launch kept no sealed value")
				}

				f.end(t, first, actor)
				if got, err := os.ReadFile(written); err != nil || !bytes.Contains(got, []byte(forwardedCanary)) {
					t.Fatalf("the first session's end took the value from the second, which is still handed it (%v)", err)
				}
				if _, raw, ok := f.account(t, first); !ok {
					t.Fatal("the first run's account went with a mask handed to another session: an engine that dies now loses it")
				} else {
					refuseInClear(t, "the first run's account", raw, forwardedCanary)
				}
				listed, err := UnprovenToolFiles(f.m.engineDataDir())
				if err != nil || len(listed) == 0 || listed[0].Run != first || !strings.Contains(listed[0].Reason, second) {
					t.Fatalf("listed %+v (%v); want the first run's files, with the session to wait for", listed, err)
				}

				if crash {
					t.Setenv("SESSION_VALUE_TEST_REGION", rotatedForwarded)
					f.crashAndStartAgain(t)
				} else {
					f.end(t, second, actor)
				}
				refuseHeld(t, "once the last session of the home is gone", forwardedCanary, written)
				if listed, err := UnprovenToolFiles(f.m.engineDataDir()); err != nil || len(listed) != 0 {
					t.Fatalf("listed %+v (%v); want nothing once the mask completed", listed, err)
				}
				if _, raw, ok := f.account(t, first); ok {
					t.Fatalf("the first run's account outlived the mask that completed: %s", raw)
				}
				if strings.Contains(logged.String(), kept.Sealed) {
					t.Fatal("the engine's log holds the sealed values")
				}
				refuseInClear(t, "the engine's log", []byte(logged.String()), forwardedCanary)
			})
		}
	})
}
