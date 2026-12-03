// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package consoleviews_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/consoleviews"
)

// TestSessionEmailFollowsTheEmailColumn: email is opt-in per event (the Email column of
// Settings › Notifications, `emailEvents` in the person's settings), quiet hours hold it,
// and the browser's own device choice does not reach it.
func TestSessionEmailFollowsTheEmailColumn(t *testing.T) {
	h := newHarness(t)
	root := h.rootLogin()
	ten := h.createOrg(root, "email-choices")
	other := h.createOrg(root, "email-other")
	ctx := context.Background()
	seed := func(tenant model.TenantID, owner string, state map[string]any, quiet map[string]any) {
		t.Helper()
		settings, _ := json.Marshal(map[string]any{"state": state})
		body := map[string]any{"preferences": map[string]string{"olivares.settings": string(settings)}}
		if quiet != nil {
			body["quiet_hours"] = quiet
		}
		params, _ := json.Marshal(body)
		if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(consoleviews.SavedViewKind)
			if err != nil {
				return err
			}
			_, err = repo.Create(ctx, model.Record{"owner": "user:" + owner, "feature_id": "ui-state", "name": "ui-state", "params": string(params), "shared": false})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	chosen, untouched, browserOnly, quietNow, otherTenant := model.NewID().String(), model.NewID().String(),
		model.NewID().String(), model.NewID().String(), model.NewID().String()
	seed(ten, chosen, map[string]any{
		"emailEvents": map[string]bool{"needsYou": true, "finished": false, "failed": true},
		// The browser's device choice names another browser: email does not depend on it.
		"sessionNotificationsFor": `["someone-else","tenant"]`,
	}, nil)
	seed(ten, untouched, map[string]any{"notificationEvents": map[string]bool{"needsYou": true}}, nil)
	seed(ten, browserOnly, map[string]any{"emailEvents": map[string]bool{}}, nil)
	seed(ten, quietNow, map[string]any{"emailEvents": map[string]bool{"needsYou": true}},
		quiet(true, "00:00", "00:00", "UTC", everyDay...))
	seed(other, otherTenant, map[string]any{"emailEvents": map[string]bool{"needsYou": true}}, nil)
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		tenant model.TenantID
		owner  string
		kind   string
		want   bool
	}{
		{"needs you, chosen", ten, chosen, "approval", true},
		{"finished, not chosen", ten, chosen, "finished", false},
		{"failed, chosen", ten, chosen, "failed", true},
		{"an unknown kind", ten, chosen, "started", false},
		{"no email choice made: email is opt-in", ten, untouched, "approval", false},
		{"an empty email choice", ten, browserOnly, "approval", false},
		{"no preferences at all", ten, model.NewID().String(), "approval", false},
		{"held by quiet hours", ten, quietNow, "approval", false},
		{"another tenant's choice stays there", ten, otherTenant, "approval", false},
		{"chosen in its own tenant", other, otherTenant, "approval", true},
	} {
		err := h.st.View(ctx, tc.tenant, func(sc store.Scope) error {
			allowed, err := consoleviews.SessionEmailAllowed(ctx, sc, tc.owner, tc.kind, now)
			if err == nil && allowed != tc.want {
				t.Errorf("%s: allowed=%v want=%v", tc.name, allowed, tc.want)
			}
			return err
		})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
	}
}

// TestSessionMailLanguageIsThePersonsOwn: a session mail is written in the language the
// person chose in the console (`olivares.lang` on their own settings row), read in the
// session's tenant; none chosen is "", and another tenant's row stays there.
func TestSessionMailLanguageIsThePersonsOwn(t *testing.T) {
	h := newHarness(t)
	root := h.rootLogin()
	ten := h.createOrg(root, "mail-language")
	other := h.createOrg(root, "mail-language-other")
	ctx := context.Background()
	seed := func(tenant model.TenantID, owner string, preferences map[string]string) {
		t.Helper()
		params, _ := json.Marshal(map[string]any{"preferences": preferences})
		if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(consoleviews.SavedViewKind)
			if err != nil {
				return err
			}
			_, err = repo.Create(ctx, model.Record{"owner": "user:" + owner, "feature_id": "ui-state", "name": "ui-state", "params": string(params), "shared": false})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	spanish, unchosen, german := model.NewID().String(), model.NewID().String(), model.NewID().String()
	seed(ten, spanish, map[string]string{"olivares.lang": "es"})
	seed(ten, unchosen, map[string]string{"olivares.sessions.sidePane": "open"})
	seed(other, german, map[string]string{"olivares.lang": "de"})
	for _, tc := range []struct {
		name   string
		tenant model.TenantID
		owner  string
		want   string
	}{
		{"chosen", ten, spanish, "es"},
		{"a row without a language", ten, unchosen, ""},
		{"no row", ten, model.NewID().String(), ""},
		{"another tenant's choice stays there", ten, german, ""},
		{"chosen in its own tenant", other, german, "de"},
	} {
		err := h.st.View(ctx, tc.tenant, func(sc store.Scope) error {
			got, err := consoleviews.SessionMailLanguage(ctx, sc, tc.owner)
			if err == nil && got != tc.want {
				t.Errorf("%s: language %q want %q", tc.name, got, tc.want)
			}
			return err
		})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
	}
}

// TestSessionMailReadsStayInTheirTenant: what a session mail reads of a person (their Email
// column and their language) is read in the session's tenant only. It runs on SQLite and,
// when configured, on PostgreSQL, where row-level security keeps one tenant's row out of
// another's reads.
func TestSessionMailReadsStayInTheirTenant(t *testing.T) {
	for _, kind := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(kind), func(t *testing.T) {
			cfg := store.Config{Engine: kind, DSN: filepath.Join(t.TempDir(), "mail.db"), Debug: true}
			if kind == store.EnginePostgres {
				pg := enginetest.IsolatedPostgres(t)
				cfg = store.Config{Engine: kind, DSN: pg.App, Debug: true}
			}
			ctx := context.Background()
			st, err := engine.Open(ctx, cfg, consoleviews.New().RegisterSchema)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			var ten, other model.TenantID
			if err := st.System(ctx, func(sys store.SystemScope) error {
				if _, err := sys.EnsureSystemTenant(ctx); err != nil {
					return err
				}
				for slug, id := range map[string]*model.TenantID{"mail-a": &ten, "mail-b": &other} {
					org, err := sys.CreateOrg(ctx, model.Org{Name: slug, Slug: slug, Status: model.StatusActive})
					if err != nil {
						return err
					}
					*id = org.TenantID
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			// The same person keeps a row in each tenant: Spanish mail of failures in one,
			// none chosen in the other.
			person := model.NewID().String()
			settings, _ := json.Marshal(map[string]any{"state": map[string]any{"emailEvents": map[string]bool{"failed": true}}})
			for tenant, preferences := range map[model.TenantID]map[string]string{
				ten:   {"olivares.lang": "es", "olivares.settings": string(settings)},
				other: {"olivares.sessions.sidePane": "open"},
			} {
				params, _ := json.Marshal(map[string]any{"preferences": preferences})
				if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
					repo, err := sc.Ext(consoleviews.SavedViewKind)
					if err != nil {
						return err
					}
					_, err = repo.Create(ctx, model.Record{"owner": "user:" + person, "feature_id": "ui-state", "name": "ui-state", "params": string(params), "shared": false})
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
			for _, tc := range []struct {
				name      string
				tenant    model.TenantID
				wantLang  string
				wantEmail bool
			}{
				{"its own tenant", ten, "es", true},
				{"another tenant's row stays there", other, "", false},
			} {
				if err := st.View(ctx, tc.tenant, func(sc store.Scope) error {
					lang, err := consoleviews.SessionMailLanguage(ctx, sc, person)
					if err != nil {
						return err
					}
					email, err := consoleviews.SessionEmailAllowed(ctx, sc, person, "failed", now)
					if err != nil {
						return err
					}
					if lang != tc.wantLang || email != tc.wantEmail {
						t.Errorf("%s: language %q email %v, want %q %v", tc.name, lang, email, tc.wantLang, tc.wantEmail)
					}
					return nil
				}); err != nil {
					t.Fatalf("%s: %v", tc.name, err)
				}
			}
		})
	}
}
