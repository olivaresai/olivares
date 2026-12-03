// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/auth"
)

// V25: the session tile tells the session's last words. The engine serves them as
// last_message on the live reads: the last assistant message of the session's transcript,
// trimmed to what two lines show, to whoever may read that conversation (sessions:output:read)
// and to nobody else.

// denyOutputTo withholds the conversation permission from one person, as a role without it
// does, and leaves every other permission, the live read included, as it was.
type denyOutputTo struct{ email string }

func (d denyOutputTo) Evaluate(_ context.Context, req auth.Request) (auth.Decision, error) {
	if req.Permission == permRunOutput && req.Principal.Email == d.email {
		return auth.Decision{Allow: false, Reason: "no conversation", Class: auth.ClassPolicy}, nil
	}
	return auth.Decision{Allow: true}, nil
}

// lastMessageFixture is newMoveFixtureWith over a harness that carries a deny overlay.
func lastMessageFixture(t *testing.T, transcript string, policy auth.PolicyEvaluator) *moveFixture {
	t.Helper()
	fr := &fakeRunner{initSID: moveTestSID}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarnessWithPolicy(t, m, policy)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	hdr := tenantHdr(tenant)
	configA, userA, _, _ := twoHomes(t)
	r := h.doJSON("POST", "/v1/m/sessions/provider-profiles", admin,
		map[string]any{"driver": "claude", "config_home": configA, "user_home": userA, "display_name": "Account A"}, hdr)
	if r.code != http.StatusCreated {
		t.Fatalf("profile = %d %s", r.code, r.raw)
	}
	f := &moveFixture{m: m, h: h, admin: admin, tenant: tenant, fr: fr, hdr: hdr, homeA: configA}
	f.a = r.body["profile_ref"].(string)
	r = h.doJSON("POST", "/v1/m/sessions/runs", admin,
		map[string]any{"transport": "stream-json", "permission_mode": "default", "isolation": "native", "provider_profile_ref": f.a}, hdr)
	if r.code != http.StatusCreated {
		t.Fatalf("launch = %d %s", r.code, r.raw)
	}
	f.runRef = r.body["run_ref"].(string)
	waitFor(t, "session id capture", func() bool {
		d, _ := m.getRun(context.Background(), tenant, f.runRef)
		return d.ClaudeSessionID == moveTestSID
	})
	seedClaudeState(t, configA, moveTestSID)
	writeFile(t, filepath.Join(configA, "projects", moveTestProject, moveTestSID+".jsonl"), transcript)
	return f
}

// liveRowOfRun is the live row the plane keeps for the fixture's run, as the list answers it.
func (f *moveFixture) liveRowOfRun(t *testing.T, token string, hdr map[string]string) map[string]any {
	t.Helper()
	var row map[string]any
	waitFor(t, "the live row of the run", func() bool {
		r := f.h.do("GET", "/v1/m/sessions/live", token, hdr)
		items, _ := r.body["items"].([]any)
		for _, it := range items {
			if one, ok := it.(map[string]any); ok && one["run_ref"] == f.runRef {
				row = one
				return true
			}
		}
		return false
	})
	return row
}

// assistantLine is one transcript record of the tool answering with text.
func assistantLine(text string) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":"2026-10-14T12:00:00.000Z","message":{"content":[{"type":"text","text":%q}]}}`+"\n", text)
}

// The words are the LAST ASSISTANT message: not the person's later request, not an earlier
// answer. The list and the read by live_ref say the same.
func TestLiveLastMessage_IsTheLastAssistantMessageOnTheListAndByID(t *testing.T) {
	f := lastMessageFixture(t, messagesTranscript, nil)
	const want = "PostgreSQL needs a separate down migration."

	row := f.liveRowOfRun(t, f.admin, f.hdr)
	if got := row["last_message"]; got != want {
		t.Fatalf("list last_message = %v, want %q: %v", got, want, row)
	}
	if v, has := row["last_message_withheld"]; has {
		t.Fatalf("words served to who may read them carry last_message_withheld %v", v)
	}
	ref, _ := row["live_ref"].(string)
	r := f.h.do("GET", "/v1/m/sessions/live/by-id/"+ref, f.admin, f.hdr)
	if r.code != http.StatusOK || r.body["last_message"] != want {
		t.Fatalf("by-id = %d %s, want last_message %q", r.code, r.raw, want)
	}
}

// Two lines of a tile hold a few hundred characters: the engine cuts the message there and
// marks the cut, and a message that spans lines is one run of words.
func TestLiveLastMessage_IsTrimmedToWhatTwoLinesShow(t *testing.T) {
	long := strings.Repeat("alpha beta gamma ", 100)
	f := lastMessageFixture(t, assistantLine("First line\n\n  second   line"), nil)
	if got := f.liveRowOfRun(t, f.admin, f.hdr)["last_message"]; got != "First line second line" {
		t.Fatalf("a message over lines = %q, want %q", got, "First line second line")
	}

	g := lastMessageFixture(t, assistantLine(long), nil)
	got, _ := g.liveRowOfRun(t, g.admin, g.hdr)["last_message"].(string)
	if got == "" || utf8.RuneCountInString(got) > 300 || !strings.HasSuffix(got, "…") || strings.Contains(got, "\n") {
		t.Fatalf("a long message = %q (%d runes), want at most 300 ending in an ellipsis", got, utf8.RuneCountInString(got))
	}
}

// A session that has said nothing yet has no last_message: the key is absent, never empty,
// and the row does not say it was withheld, because nothing was.
func TestLiveLastMessage_IsAbsentUntilTheToolHasAnswered(t *testing.T) {
	f := lastMessageFixture(t, `{"type":"user","timestamp":"2026-10-14T10:00:00.000Z","message":{"role":"user","content":"Plan the migration"}}`+"\n", nil)
	row := f.liveRowOfRun(t, f.admin, f.hdr)
	if v, has := row["last_message"]; has {
		t.Fatalf("a session with no answer carries last_message %v", v)
	}
	if v, has := row["last_message_withheld"]; has {
		t.Fatalf("a session with no answer says its words were withheld: %v", v)
	}
}

// The conversation is read under sessions:output:read and the run's own authorization, and a
// read of it is recorded. The live read alone is not that permission: a person who may see
// the row and may not read the conversation gets the row without the words, and the row says
// they were withheld (last_message_withheld), so a tile does not take it for a session that
// has not answered yet and put other words in their place.
func TestLiveLastMessage_IsWithheldFromWhoMayNotReadTheConversation(t *testing.T) {
	f := lastMessageFixture(t, messagesTranscript, denyOutputTo{email: "root@x.io"})
	row := f.liveRowOfRun(t, f.admin, f.hdr)
	if v, has := row["last_message"]; has {
		t.Fatalf("a caller without sessions:output:read reads last_message %v", v)
	}
	if row["last_message_withheld"] != true {
		t.Fatalf("list row withheld from the caller does not say so: last_message_withheld = %v: %v", row["last_message_withheld"], row)
	}
	ref, _ := row["live_ref"].(string)
	r := f.h.do("GET", "/v1/m/sessions/live/by-id/"+ref, f.admin, f.hdr)
	if r.code != http.StatusOK {
		t.Fatalf("by-id = %d %s: the row itself stays readable", r.code, r.raw)
	}
	if strings.Contains(r.raw, "PostgreSQL needs") || strings.Contains(r.raw, `"last_message"`) {
		t.Fatalf("by-id carries the conversation to a caller without sessions:output:read: %s", r.raw)
	}
	if r.body["last_message_withheld"] != true {
		t.Fatalf("by-id withheld from the caller does not say so: %s", r.raw)
	}
}

// Another organization reads neither the row nor its words, by list or by reference.
func TestLiveLastMessage_NeverCrossesTenants(t *testing.T) {
	f := lastMessageFixture(t, messagesTranscript, nil)
	row := f.liveRowOfRun(t, f.admin, f.hdr)
	ref, _ := row["live_ref"].(string)

	other := f.h.createOrg(f.admin, "other")
	list := f.h.do("GET", "/v1/m/sessions/live", f.admin, tenantHdr(other))
	if list.code != http.StatusOK || strings.Contains(list.raw, f.runRef) || strings.Contains(list.raw, "PostgreSQL needs") {
		t.Fatalf("another organization's live list = %d %s", list.code, list.raw)
	}
	one := f.h.do("GET", "/v1/m/sessions/live/by-id/"+ref, f.admin, tenantHdr(other))
	if one.code != http.StatusNotFound || strings.Contains(one.raw, "PostgreSQL needs") {
		t.Fatalf("another organization's read by live_ref = %d %s, want 404 with no words", one.code, one.raw)
	}
}
