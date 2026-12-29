// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const (
	ownCommandsPath = "/v1/m/sessions/quick-commands"
	savedPrompt     = "Review the changes on this branch.\nSay what is wrong, not what is right."
)

func commandNames(r resp) string {
	var names []string
	items, _ := r.body["items"].([]any)
	for _, it := range items {
		command, _ := it.(map[string]any)
		names = append(names, fmt.Sprint(command["name"]))
	}
	return strings.Join(names, ",")
}

func TestAPersonKeepsTheirOwnCommands(t *testing.T) {
	d := newDepartmentFolders(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	hdr := tenantHdr(d.tenant)
	own := func(who, method, suffix string, body any) resp {
		if body == nil {
			return d.do(method, ownCommandsPath+suffix, d.tokens[who], hdr)
		}
		return d.doJSON(method, ownCommandsPath+suffix, d.tokens[who], body, hdr)
	}

	// Noah and Ava are each confined to a department; Ned to none.
	made := own("noah", http.MethodPost, "", map[string]any{"name": "  Review ", "prompt": savedPrompt})
	if made.code != http.StatusCreated || made.body["name"] != "Review" || made.body["prompt"] != savedPrompt || made.body["version"] != float64(1) {
		t.Fatalf("save = %d %s", made.code, made.raw)
	}
	id, _ := made.body["id"].(string)
	if r := own("noah", http.MethodPost, "", map[string]any{"name": "a first one", "prompt": "/compact"}); r.code != http.StatusCreated {
		t.Fatalf("save another = %d %s", r.code, r.raw)
	}
	if r := own("noah", http.MethodGet, "", nil); r.code != http.StatusOK || commandNames(r) != "a first one,Review" {
		t.Fatalf("list = %d %s, want both by name", r.code, r.raw)
	}

	for _, who := range []string{"ava", "ned", "emma", "lex"} {
		if r := own(who, http.MethodGet, "", nil); r.code != http.StatusOK || strings.Contains(r.raw, "Review") {
			t.Errorf("%s lists %d %s, want nothing of Noah's", who, r.code, r.raw)
		}
		if r := own(who, http.MethodPatch, "/"+id, map[string]any{"prompt": "other"}); r.code != http.StatusNotFound {
			t.Errorf("%s changes Noah's command = %d %s, want 404", who, r.code, r.raw)
		}
		if r := own(who, http.MethodDelete, "/"+id, nil); r.code != http.StatusNotFound {
			t.Errorf("%s deletes Noah's command = %d %s, want 404", who, r.code, r.raw)
		}
	}
	// The same name is free in someone else's library.
	if r := own("ava", http.MethodPost, "", map[string]any{"name": "Review", "prompt": "hers"}); r.code != http.StatusCreated {
		t.Errorf("Ava saves the same name = %d %s", r.code, r.raw)
	}

	changed := own("noah", http.MethodPatch, "/"+id, map[string]any{"name": "Review the branch", "version": 1})
	if changed.code != http.StatusOK || changed.body["name"] != "Review the branch" || changed.body["prompt"] != savedPrompt || changed.body["version"] != float64(2) {
		t.Fatalf("change = %d %s, want the new name, the prompt kept and version 2", changed.code, changed.raw)
	}
	if r := own("noah", http.MethodPatch, "/"+id, map[string]any{"prompt": "late", "version": 1}); r.code != http.StatusConflict {
		t.Errorf("a change made on an old version = %d %s, want 409", r.code, r.raw)
	}
	// The same values again change nothing, and record nothing.
	if r := own("noah", http.MethodPatch, "/"+id, map[string]any{"name": "Review the branch"}); r.code != http.StatusOK || r.body["version"] != float64(2) {
		t.Errorf("the same name again = %d %s, want version 2 still", r.code, r.raw)
	}
	if r := own("noah", http.MethodDelete, "/"+id, nil); r.code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", r.code, r.raw)
	}
	if r := own("noah", http.MethodGet, "", nil); commandNames(r) != "a first one" {
		t.Errorf("after the delete the list is %s", r.raw)
	}

	for action, want := range map[string]int{"created": 3, "updated": 1, "deleted": 1} {
		entries := acctAuditsOf(t, d.m, d.tenant, "sessions.quick_command."+action)
		if len(entries) != want {
			t.Errorf("the ledger holds %d %s entries, want %d", len(entries), action, want)
		}
		for _, e := range entries {
			if meta := fmt.Sprint(e.meta); strings.Contains(meta, "Review") || e.meta["sha256"] == nil {
				t.Errorf("a person's own command is recorded as %s; want its hash, and neither its name nor its text", meta)
			}
		}
	}
	if e := acctAuditsOf(t, d.m, d.tenant, "sessions.quick_command.deleted"); len(e) == 1 &&
		(string(e[0].targetID) != id || e[0].actor != "user:"+d.ids["noah"].String()) {
		t.Errorf("the delete is recorded for %s by %s", e[0].targetID, e[0].actor)
	}
}

func TestAFoldersCommandsFollowTheFoldersRights(t *testing.T) {
	d := newDepartmentFolders(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	list := folderRefRoute{http.MethodGet, "/quick-commands", nil}
	save := folderRefRoute{http.MethodPost, "/quick-commands", map[string]any{"name": "Review", "prompt": savedPrompt}}

	// Noah, an editor confined to Engineering, shares a command in its folder.
	made := d.call("noah", d.engShared, save)
	if made.code != http.StatusCreated {
		t.Fatalf("Noah shares a command = %d %s", made.code, made.raw)
	}
	id, _ := made.body["id"].(string)
	one := func(method string, body map[string]any) folderRefRoute {
		return folderRefRoute{method, "/quick-commands/" + id, body}
	}
	if r := d.call("emma", d.engShared, list); r.code != http.StatusOK || commandNames(r) != "Review" {
		t.Errorf("the organization's owner lists it = %d %s", r.code, r.raw)
	}

	// Another department does not know the folder, and no request of theirs reaches the command.
	for _, who := range []string{"ava", "leo", "vic", "lex", "xena"} {
		for _, rc := range []folderRefRoute{list, save, one(http.MethodPatch, map[string]any{"name": "x"}), one(http.MethodDelete, nil)} {
			got := d.call(who, d.engShared, rc)
			sameAnswer(t, rc.String()+" by "+who, got, d.call(who, "ws_never_issued", rc))
			if got.code/100 == 2 || strings.Contains(got.raw, "branch") {
				t.Errorf("%s by %s = %d %s", rc, who, got.code, got.raw)
			}
		}
	}

	// A command is reached through its own folder only.
	if r := d.call("noah", d.homes["noah"], one(http.MethodDelete, nil)); r.code != http.StatusNotFound {
		t.Errorf("a delete through another folder = %d %s, want 404", r.code, r.raw)
	}

	// Vic, a viewer of Legal, uses what is shared in Legal's folder and changes none of it.
	if r := d.call("emma", d.legalShared, save); r.code != http.StatusCreated {
		t.Fatalf("the owner shares a command in Legal = %d %s", r.code, r.raw)
	}
	if r := d.call("vic", d.legalShared, list); r.code != http.StatusOK || commandNames(r) != "Review" {
		t.Errorf("a viewer lists the folder's commands = %d %s", r.code, r.raw)
	}
	if r := d.call("vic", d.legalShared, save); r.code != http.StatusForbidden {
		t.Errorf("a viewer shares a command = %d %s, want 403", r.code, r.raw)
	}

	// Two people change one command: the second is told.
	if r := d.call("emma", d.engShared, one(http.MethodPatch, map[string]any{"prompt": "Review it all.", "version": 1})); r.code != http.StatusOK {
		t.Fatalf("the owner changes it = %d %s", r.code, r.raw)
	}
	if r := d.call("noah", d.engShared, one(http.MethodPatch, map[string]any{"prompt": "Mine.", "version": 1})); r.code != http.StatusConflict {
		t.Errorf("Noah's change on top of it = %d %s, want 409", r.code, r.raw)
	}

	entries := acctAuditsOf(t, d.m, d.tenant, "sessions.workspace_command.updated")
	if len(entries) != 1 || entries[0].meta["workspace_ref"] != d.engShared || entries[0].meta["name"] != "Review" ||
		strings.Contains(fmt.Sprint(entries[0].meta), "Review it all") {
		t.Errorf("the change is recorded as %v; want the folder and the name, without the text", entries)
	}

	// What was shared in a folder goes with its registration.
	if r := d.call("emma", d.engShared, folderRefRoute{http.MethodDelete, "", nil}); r.code != http.StatusOK {
		t.Fatalf("deregister = %d %s", r.code, r.raw)
	}
	left, err := d.m.folderCommands(t.Context(), d.tenant, d.engShared, "", "").list(t.Context())
	if err != nil || len(left.Items) != 0 {
		t.Errorf("the removed folder keeps %v, %v", left.Items, err)
	}
	if n := len(acctAuditsOf(t, d.m, d.tenant, "sessions.workspace_command.deleted")); n != 1 {
		t.Errorf("the ledger holds %d deletions of shared commands, want 1", n)
	}
}

func TestASavedCommandIsRefusedWhenItIsNotOne(t *testing.T) {
	m := New()
	h := newHarness(t, m)
	admin := h.adminLogin()
	hdr := tenantHdr(h.createOrg(admin, "commands"))
	if r := h.doJSON(http.MethodPost, ownCommandsPath, admin, map[string]any{"name": "Review", "prompt": "x"}, hdr); r.code != http.StatusCreated {
		t.Fatalf("save = %d %s", r.code, r.raw)
	}
	for what, c := range map[string]struct {
		body map[string]any
		want int
	}{
		"no name":              {map[string]any{"prompt": "x"}, http.StatusBadRequest},
		"a blank name":         {map[string]any{"name": "  ", "prompt": "x"}, http.StatusBadRequest},
		"a name too long":      {map[string]any{"name": strings.Repeat("n", maxRunNameRunes+1), "prompt": "x"}, http.StatusBadRequest},
		"a name of two lines":  {map[string]any{"name": "a\nb", "prompt": "x"}, http.StatusBadRequest},
		"no prompt":            {map[string]any{"name": "a"}, http.StatusBadRequest},
		"a blank prompt":       {map[string]any{"name": "a", "prompt": " \n"}, http.StatusBadRequest},
		"a prompt too long":    {map[string]any{"name": "a", "prompt": strings.Repeat("p", maxQuickCommandPromptBytes+1)}, http.StatusBadRequest},
		"a prompt with a NUL":  {map[string]any{"name": "a", "prompt": "a\x00b"}, http.StatusBadRequest},
		"a field not offered":  {map[string]any{"name": "a", "prompt": "x", "owner": "someone"}, http.StatusBadRequest},
		"a name already there": {map[string]any{"name": "REVIEW", "prompt": "x"}, http.StatusConflict},
	} {
		if r := h.doJSON(http.MethodPost, ownCommandsPath, admin, c.body, hdr); r.code != c.want {
			t.Errorf("%s = %d %s, want %d", what, r.code, r.raw, c.want)
		}
	}
	// Two requests at once do not both take a name that is free.
	saved := make(chan int, 8)
	for range cap(saved) {
		go func() {
			saved <- h.doJSON(http.MethodPost, ownCommandsPath, admin, map[string]any{"name": "Twice", "prompt": "x"}, hdr).code
		}()
	}
	codes := map[int]int{}
	for range cap(saved) {
		codes[<-saved]++
	}
	if codes[http.StatusCreated] != 1 || codes[http.StatusConflict] != cap(saved)-1 {
		t.Errorf("eight requests for one name = %v, want one 201 and seven 409", codes)
	}
	if r := h.doJSON(http.MethodPatch, ownCommandsPath+"/not-an-id", admin, map[string]any{"name": "a"}, hdr); r.code != http.StatusNotFound {
		t.Errorf("change of an unknown id = %d %s, want 404", r.code, r.raw)
	}
	if r := h.do(http.MethodGet, ownCommandsPath, admin, hdr); commandNames(r) != "Review,Twice" {
		t.Errorf("a refused command was saved: %s", r.raw)
	}
}

// A session acts with its person's rights, and may not rewrite what they will send next.
func TestASessionDoesNotChangeSavedCommands(t *testing.T) {
	person := auth.Principal{UserID: model.NewID()}
	session := person
	session.SessionIdentity = "osn_test"
	r := httptest.NewRequest(http.MethodPost, ownCommandsPath, nil)
	if _, err := changeableCommands(r, api.ModuleContext{Principal: person, Data: api.NewScopedData(nil, "")}, ownCommands); err != nil {
		t.Fatalf("a person changes their own = %v", err)
	}
	var refused *runErr
	if _, err := changeableCommands(r, api.ModuleContext{Principal: session}, ownCommands); !errors.As(err, &refused) || refused.status != http.StatusForbidden {
		t.Errorf("a session changes them = %v, want 403", err)
	}
	if _, err := ownCommands(r, api.ModuleContext{}); !errors.As(err, &refused) || refused.status != http.StatusForbidden {
		t.Errorf("a credential of no person = %v, want 403", err)
	}
}

// Both libraries are kept on SQLite and PostgreSQL across a restart, bounded, and apart.
func TestSavedCommandsPersistOnBothStores(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			ctx := context.Background()
			m, st := openProfileModule(t, be, nil)
			tenant := ensureTenant(t, st, "commands-"+be.name)
			user := model.NewID()
			own := func(m *Module) commandLibrary {
				l := m.folderCommands(ctx, tenant, user.String(), "user:"+user.String(), "user")
				l.kind, l.column = quickCommandKind, colQuickOwner
				return l
			}
			for i := range maxQuickCommands {
				if _, err := own(m).create(ctx, createQuickCommandRequest{Name: fmt.Sprintf("command %03d", i), Prompt: "\u00e9 \u6f22\u5b57\n\ttwo lines"}); err != nil {
					t.Fatalf("command %d: %v", i, err)
				}
			}
			var refused *runErr
			if _, err := own(m).create(ctx, createQuickCommandRequest{Name: "one more", Prompt: "x"}); !errors.As(err, &refused) || refused.status != http.StatusConflict {
				t.Errorf("command %d = %v, want 409", maxQuickCommands+1, err)
			}
			if _, err := m.folderCommands(ctx, tenant, "ws_a", "", "").create(ctx, createQuickCommandRequest{Name: "shared", Prompt: "x"}); err != nil {
				t.Fatalf("share: %v", err)
			}

			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			m, _ = openProfileModule(t, be, nil)
			mine, err := own(m).list(ctx)
			if err != nil || len(mine.Items) != maxQuickCommands || mine.Items[7].Name != "command 007" || mine.Items[7].Prompt != "\u00e9 \u6f22\u5b57\n\ttwo lines" {
				t.Fatalf("after the restart: %d commands, %v", len(mine.Items), err)
			}
			for ref, want := range map[string]int{"ws_a": 1, "ws_b": 0} {
				if got, err := m.folderCommands(ctx, tenant, ref, "", "").list(ctx); err != nil || len(got.Items) != want {
					t.Errorf("%s holds %v, %v; want %d", ref, got.Items, err, want)
				}
			}
		})
	}
}
