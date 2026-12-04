// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const useCanary = "cs12-F7p/q+9&Y=4%a?L8kZ2vN6wR3x"

type useEntry struct {
	event     model.AuditEvent
	canonical string
}

func useEntries(t *testing.T, st store.Store, action string) []useEntry {
	t.Helper()
	var entries []useEntry
	err := st.AuthView(t.Context(), func(as store.AuthScope) error {
		return as.Audit().(store.CanonicalWalker).WalkCanonical(t.Context(), 1, func(e model.AuditEvent, meta string, _ []byte) error {
			if e.Action == action {
				entries = append(entries, useEntry{e, meta})
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// recordingSecretStore is the store as the composition root wires it where the running
// edition holds session-secrets (Olivares AI Engineer and Business, EDITIONS.md X5): uses
// go in the record.
func recordingSecretStore(st store.Store, sealer auth.SecretSealer) *auth.SecretStore {
	s := auth.NewSecretStore(st, sealer)
	s.RecordUsesWhen(func() bool { return true })
	return s
}
func useFixture(t *testing.T) (store.Store, *auth.SecretStore, auth.Principal) {
	t.Helper()
	st := testStore(t)
	s := recordingSecretStore(st, secretTestSealer{})
	p := adminActor()
	if _, err := s.Put(t.Context(), p, auth.GlobalSecretScope, "env/record-test", useCanary, ""); err != nil {
		t.Fatal(err)
	}
	return st, s, p
}

// The brief specifies the type and semantics but not Go field spellings. Inspect
// the public use argument rather than inventing additional compile-time symbols.
func resolveUse(t *testing.T, s *auth.SecretStore, scope model.TenantID, name string, p auth.Principal, session string) ([]byte, error) {
	t.Helper()
	method := reflect.ValueOf(s).MethodByName("ResolveFor")
	if !method.IsValid() {
		t.Fatal("ResolveFor is missing: a use cannot carry its person and session")
	}
	use := reflect.New(method.Type().In(3)).Elem()
	set := func(names []string, values ...any) {
		t.Helper()
		for _, name := range names {
			f := use.FieldByName(name)
			if !f.IsValid() || !f.CanSet() {
				continue
			}
			for _, v := range values {
				x := reflect.ValueOf(v)
				if x.Type().AssignableTo(f.Type()) {
					f.Set(x)
					return
				}
				if x.Kind() == reflect.String && f.Kind() == reflect.String {
					f.SetString(x.String())
					return
				}
			}
		}
		t.Fatalf("SecretUse needs a public field for %s", names[0])
	}
	set([]string{"Kind"}, "session")
	set([]string{"Person", "PersonID", "Actor", "Principal"}, p, p.UserID, p.UserID.String())
	set([]string{"Session", "SessionID"}, session)
	out := method.Call([]reflect.Value{reflect.ValueOf(t.Context()), reflect.ValueOf(scope), reflect.ValueOf(name), use})
	var err error
	if !out[1].IsNil() {
		err = out[1].Interface().(error)
	}
	return out[0].Bytes(), err
}
func useValueForms() []string {
	hash := sha256.Sum256([]byte(useCanary))
	return []string{useCanary, base64.StdEncoding.EncodeToString([]byte(useCanary)), base64.RawStdEncoding.EncodeToString([]byte(useCanary)), base64.URLEncoding.EncodeToString([]byte(useCanary)), url.QueryEscape(useCanary), url.PathEscape(useCanary), hex.EncodeToString(hash[:]), base64.StdEncoding.EncodeToString(hash[:])}
}
func containsUseValue(text string) bool {
	for _, value := range useValueForms() {
		if strings.Contains(text, value) {
			return true
		}
	}
	return false
}
func assertNoUseValue(t *testing.T, text string) {
	t.Helper()
	if containsUseValue(text) {
		t.Error("secret material appeared in record, log, or error")
	}
}
func TestRecordOfAUseNeverHoldsTheValue(t *testing.T) {
	st, s, p := useFixture(t)
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	value, err := resolveUse(t, s, auth.GlobalSecretScope, "env/record-test", p, "session-record")
	if err != nil {
		assertNoUseValue(t, err.Error())
		t.Fatal("use failed")
	}
	if string(value) != useCanary {
		t.Fatal("value was not returned")
	}
	entries := useEntries(t, st, "secret.use")
	if len(entries) != 1 {
		t.Fatalf("use returned before exactly one entry was committed: %d", len(entries))
	}
	e := entries[0]
	if err := st.AuthView(t.Context(), func(as store.AuthScope) error {
		rows, _, err := as.Secrets().List(t.Context(), model.Query{Filters: []model.Filter{{Column: "name", Op: model.OpEq, Value: "env/record-test"}}})
		if err == nil && (len(rows) != 1 || rows[0].ID != e.event.TargetID) {
			t.Error("record targets a different secret")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if e.event.Actor != p.Actor() || e.event.TargetID.IsZero() {
		t.Error("entry lacks its person or secret id")
	}
	for _, want := range []string{"env/record-test", "session-record", "session"} {
		if !strings.Contains(e.canonical, want) {
			t.Errorf("entry lacks %s", want)
		}
	}
	raw, err := json.Marshal(e.event)
	if err != nil {
		t.Fatal(err)
	}
	assertNoUseValue(t, string(raw)+e.canonical+logs.String())
	view, _, err := s.Get(t.Context(), auth.GlobalSecretScope, "env/record-test")
	if err != nil {
		t.Fatal(err)
	}
	if view.Hint != "" && strings.Contains(e.canonical, view.Hint) {
		t.Error("record contains the value's hint")
	}
	// Positive control: every encoding searched above contains its own planted value.
	for _, form := range useValueForms() {
		if !containsUseValue("prefix" + form + "suffix") {
			t.Fatal("canary search missed a planted encoding")
		}
	}
}
func TestFirstUseRecordsOncePerSecretAndSession(t *testing.T) {
	st, s, p := useFixture(t)
	if _, err := resolveUse(t, s, auth.GlobalSecretScope, "env/record-test", p, "first"); err != nil {
		t.Fatal(err)
	}
	before, _, _ := s.Get(t.Context(), auth.GlobalSecretScope, "env/record-test")
	var rowsBefore []model.SecretEntry
	st.AuthView(t.Context(), func(as store.AuthScope) error {
		var err error
		rowsBefore, _, err = as.Secrets().List(t.Context(), model.Query{})
		return err
	})
	if _, err := resolveUse(t, s, auth.GlobalSecretScope, "env/record-test", p, "first"); err != nil {
		t.Fatal(err)
	}
	after, _, _ := s.Get(t.Context(), auth.GlobalSecretScope, "env/record-test")
	// A repeat use is counted (secret_use_count_test.go) and is the secret's last use, but
	// it writes no entry and changes nothing else of the stored row.
	if after.LastUsedAt.Time().Before(before.LastUsedAt.Time()) || after.LastUsedInSession != before.LastUsedInSession {
		t.Error("a repeat use moved last use back or to another session")
	}
	st.AuthView(t.Context(), func(as store.AuthScope) error {
		rows, _, err := as.Secrets().List(t.Context(), model.Query{})
		for i := range rows {
			rows[i].LastUse = model.SecretLastUse{}
		}
		for i := range rowsBefore {
			rowsBefore[i].LastUse = model.SecretLastUse{}
		}
		if !reflect.DeepEqual(rowsBefore, rows) {
			t.Error("a repeat use changed the stored row beyond its last use")
		}
		return err
	})
	if n := len(useEntries(t, st, "secret.use")); n != 1 {
		t.Errorf("repeat session wrote %d entries", n)
	}
	if _, err := resolveUse(t, s, auth.GlobalSecretScope, "env/record-test", p, "second"); err != nil {
		t.Fatal(err)
	}
	if n := len(useEntries(t, st, "secret.use")); n != 2 {
		t.Errorf("another session needs its own entry; got %d", n)
	}
}

type failingUseStore struct{ store.Store }
type failingUseScope struct{ store.AuthScope }
type failingUseAudit struct{ store.AuditLog }

func (s failingUseStore) AuthMutate(ctx context.Context, fn func(store.AuthScope) error) error {
	return s.Store.AuthMutate(ctx, func(as store.AuthScope) error { return fn(failingUseScope{as}) })
}
func (s failingUseScope) Audit() store.AuditLog { return failingUseAudit{s.AuthScope.Audit()} }
func (a failingUseAudit) Append(context.Context, model.AuditDraft) (model.AuditEvent, error) {
	return model.AuditEvent{}, errors.New("record writer unavailable")
}
func TestAUseIsRefusedWhenItsEntryCannotBeWritten(t *testing.T) {
	st, _, p := useFixture(t)
	s := recordingSecretStore(failingUseStore{st}, secretTestSealer{})
	value, err := resolveUse(t, s, auth.GlobalSecretScope, "env/record-test", p, "refused")
	if err == nil || len(value) != 0 {
		t.Fatal("unrecorded use must return an error and no value")
	}
	assertNoUseValue(t, err.Error())
	if strings.ContainsAny(err.Error(), "\r\n") {
		t.Error("refusal must be one sentence")
	}
	if len(useEntries(t, st, "secret.use")) != 0 {
		t.Error("failed transaction left a use entry")
	}
	view, _, e := s.Get(t.Context(), auth.GlobalSecretScope, "env/record-test")
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.ValueOf(view.LastUsedAt).IsZero() {
		t.Error("failed record advanced last used")
	}
}
func TestLegacyResolveRecordsEngineUse(t *testing.T) {
	st, s, _ := useFixture(t)
	value, err := s.Resolve(t.Context(), auth.GlobalSecretScope, "env/record-test")
	if err != nil || string(value) != useCanary {
		t.Fatal("legacy Resolve no longer opens the value")
	}
	entries := useEntries(t, st, "secret.use")
	if len(entries) != 1 {
		t.Fatalf("legacy Resolve wrote %d use entries", len(entries))
	}
	if !strings.Contains(entries[0].canonical, "engine") {
		t.Error("legacy use must name kind engine")
	}
}
func TestLastUsedSurvivesSQLiteRestart(t *testing.T) {
	cfg := store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "use.db"), Debug: true}
	st, err := sqlstore.Open(t.Context(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	p := adminActor()
	s := recordingSecretStore(st, secretTestSealer{})
	if _, err = s.Put(t.Context(), p, auth.GlobalSecretScope, "env/record-test", useCanary, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = resolveUse(t, s, auth.GlobalSecretScope, "env/record-test", p, "durable-session"); err != nil {
		t.Fatal(err)
	}
	before, _, err := s.Get(t.Context(), auth.GlobalSecretScope, "env/record-test")
	if err != nil {
		t.Fatal(err)
	}
	if err = st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = sqlstore.Open(t.Context(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	after, ok, err := recordingSecretStore(st, secretTestSealer{}).Get(t.Context(), auth.GlobalSecretScope, "env/record-test")
	if err != nil || !ok || !reflect.DeepEqual(before, after) || reflect.ValueOf(after.LastUsedAt).IsZero() {
		t.Fatal("restart lost last use")
	}
	text := fmt.Sprintf("%+v", after)
	for _, want := range []string{p.UserID.String(), "durable-session"} {
		if !strings.Contains(text, want) {
			t.Errorf("last use lacks %s", want)
		}
	}
	if len(useEntries(t, st, "secret.use")) != 1 {
		t.Error("restart lost use record")
	}
}
func TestOwnVaultOpeningsKeepTheirRecord(t *testing.T) {
	for _, totp := range []bool{false, true} {
		t.Run(fmt.Sprint(totp), func(t *testing.T) {
			st := testStore(t)
			s := auth.NewSecretStore(st, secretTestSealer{})
			p := adminActor()
			scope := model.TenantID("own-vault")
			name, _ := auth.PersonalVaultName(p, "record-test")
			value := useCanary
			action := "secret.reveal"
			if totp {
				value = `{"type":"totp","totp":"otpauth://totp/Record?secret=JBSWY3DPEHPK3PXP"}`
				action = "secret.totp"
			}
			if _, err := s.Put(t.Context(), p, scope, name, value, ""); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				if totp {
					if _, err := s.VaultTOTP(t.Context(), p, scope, name, time.Now()); err != nil {
						t.Fatal(err)
					}
				} else {
					if _, err := s.Reveal(t.Context(), p, scope, name); err != nil {
						t.Fatal(err)
					}
				}
			}
			entries := useEntries(t, st, action)
			if len(entries) != 2 {
				t.Fatalf("each opening needs its existing entry, got %d", len(entries))
			}
			for _, e := range entries {
				if e.event.Actor != p.Actor() || e.event.TargetID.IsZero() {
					t.Error("vault opening lost its owner or item")
				}
				assertNoUseValue(t, e.canonical)
			}
		})
	}
}

// A backend error is deliberately contaminated: public errors and the refusal
// record must carry a safe reason, not the backend's diagnostic string.
type useBrokenSealer struct{ secretTestSealer }

func (useBrokenSealer) Open(context.Context, model.TenantID, string) ([]byte, error) {
	return nil, errors.New("cannot open " + useCanary)
}
func TestARefusedUseIsRecorded(t *testing.T) {
	st, _, p := useFixture(t)
	s := recordingSecretStore(st, useBrokenSealer{})
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	value, err := resolveUse(t, s, auth.GlobalSecretScope, "env/record-test", p, "refused-session")
	if err == nil || len(value) != 0 {
		t.Fatal("broken sealer must refuse use")
	}
	assertNoUseValue(t, err.Error()+logs.String())
	// The refusal action is deliberately not prescribed by the brief.
	found := false
	if e := st.AuthView(t.Context(), func(as store.AuthScope) error {
		return as.Audit().(store.CanonicalWalker).WalkCanonical(t.Context(), 1, func(e model.AuditEvent, meta string, _ []byte) error {
			if e.Action == "secret.put" {
				return nil
			}
			assertNoUseValue(t, meta)
			if e.Actor == p.Actor() && strings.Contains(meta, "env/record-test") && strings.Contains(meta, "refused-session") {
				var m map[string]any
				if err := json.Unmarshal([]byte(meta), &m); err != nil {
					return err
				}
				for k, v := range m {
					if (strings.Contains(k, "reason") || strings.Contains(k, "error")) && fmt.Sprint(v) != "" {
						found = true
					}
				}
			}
			return nil
		})
	}); e != nil {
		t.Fatal(e)
	}
	if !found {
		t.Error("refusal record lacks person, secret, session, or safe reason")
	}
}
