// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// WHO MAY CHANGE A KEY. Using a key is not changing it. A key's address, its value, its default
// model, its name and its state decide where every session on it sends the key and the work,
// so only who owns the key changes them: the person who added it, for their own key; the
// provider administrators (sessions:provider:admin), for a key nobody owns. Anyone else who
// may use a key (a shared one, an assigned one, the server's default) changes nothing on it,
// and the refusal is in the record. The same holds for a profile: who may launch on it does
// not change how it launches. A new address of a key is in the record, naming who moved it.

const otherEndpoint = "https://llm.elsewhere.example/v1"

// keyWrites are the writes of PATCH /providers/{ref} that change where or how a key is sent.
func keyWrites() map[string]map[string]any {
	return map[string]map[string]any{
		"rotate":        {"api_key": "sk-ant-api03-SOMEONEELSE-9876543210-WXYZ"},
		"re-point":      {"base_url": otherEndpoint},
		"re-point+key":  {"base_url": otherEndpoint, "api_key": "sk-ant-api03-SOMEONEELSE-9876543210-WXYZ"},
		"default model": {"default_model": "someone-elses-model"},
		"rename":        {"display_name": "Not yours"},
		"disable":       {"state": "disabled"},
	}
}

// recordFace is what a change would move: read by who may read the record.
func recordFace(t *testing.T, h *harness, token, ref string, hdr map[string]string) string {
	t.Helper()
	got := h.do("GET", "/v1/m/sessions/providers/"+ref, token, hdr)
	if got.code != http.StatusOK {
		t.Fatalf("reading %s = %d %s", ref, got.code, got.raw)
	}
	var b strings.Builder
	for _, k := range []string{"display_name", "base_url", "key_hint", "default_model", "state", "version"} {
		b.WriteString(k + "=" + anyString(got.body[k]) + ";")
	}
	return b.String()
}

func anyString(v any) string {
	if v == nil {
		return "<nil>"
	}
	return fmt.Sprint(v)
}

// refusedChanges counts the record's refused-change lines on the provider ref.
func refusedChanges(t *testing.T, m *Module, tenant model.TenantID, ref string) int {
	t.Helper()
	ctx := context.Background()
	rec, err := m.GetProviderRecord(ctx, tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(ctx, 0, func(ev model.AuditEvent) error {
			if ev.Action == "sessions.provider_record.change_refused" && ev.TargetID == rec.ID {
				n++
			}
			return nil
		})
	}); err != nil {
		t.Fatalf("walk audit: %v", err)
	}
	return n
}

// Two people with one key each (Community): neither changes the other's, by any write, and
// the organization's owner and the deployment administrator change neither. Each changes
// their own.
func TestNobodyButItsOwnerChangesAPersonsKey(t *testing.T) {
	k := ivanAddsHisOwnKey(t)
	hdr := tenantHdr(k.tenant)
	luis := k.h.userToken(k.root, k.tenant, "luis@two.test", "editor")
	luisKey := k.h.doJSON("POST", "/v1/m/sessions/providers", luis, map[string]any{
		"kind": "openai", "display_name": "Luis's own", "api_key": testProviderKey,
	}, hdr)
	if luisKey.code != http.StatusCreated {
		t.Fatalf("Luis adds his key = %d %s", luisKey.code, luisKey.raw)
	}
	before := recordFace(t, k.h, k.ivan, k.record, hdr)
	for who, token := range map[string]string{"a peer developer": luis, "the organization's owner": k.marta, "the deployment administrator": k.root} {
		for what, body := range keyWrites() {
			// 404 as for a key that does not exist; 403 where the write needs a right the caller
			// lacks whatever the key (disable, share), which a key that does not exist answers too.
			got := k.h.doJSON("PATCH", "/v1/m/sessions/providers/"+k.record, token, body, hdr)
			if got.code != http.StatusNotFound && got.code != http.StatusForbidden {
				t.Errorf("%s: %s of Ivan's key = %d %s, want 404 or 403", who, what, got.code, got.raw)
			}
			if unknown := k.h.doJSON("PATCH", "/v1/m/sessions/providers/prv_"+model.NewID().String(), token, body, hdr); unknown.code != got.code {
				t.Errorf("%s: %s of Ivan's key = %d, of a key that does not exist = %d: the answer tells them apart", who, what, got.code, unknown.code)
			}
		}
		if got := k.h.doJSON("POST", "/v1/m/sessions/providers/"+k.record+"/test", token, map[string]any{}, hdr); got.code != http.StatusNotFound {
			t.Errorf("%s testing Ivan's key = %d %s, want 404", who, got.code, got.raw)
		}
	}
	if after := recordFace(t, k.h, k.ivan, k.record, hdr); after != before {
		t.Errorf("Ivan's key changed under other people's writes:\n before %s\n after  %s", before, after)
	}
	if n := refusedChanges(t, k.m, k.tenant, k.record); n == 0 {
		t.Error("no refused change of Ivan's key is in the record")
	}
	// Each person changes their own.
	for who, c := range map[string]struct{ token, ref string }{"Ivan": {k.ivan, k.record}, "Luis": {luis, luisKey.body["provider_ref"].(string)}} {
		if got := k.h.doJSON("PATCH", "/v1/m/sessions/providers/"+c.ref, c.token, map[string]any{"default_model": "own-model", "display_name": who + " renamed"}, hdr); got.code != http.StatusOK {
			t.Errorf("%s changing his own key = %d %s, want 200", who, got.code, got.raw)
		}
		if got := k.h.doJSON("PATCH", "/v1/m/sessions/providers/"+c.ref, c.token, map[string]any{"api_key": "sk-ant-api03-OWNROTATION-1111111111-QRST"}, hdr); got.code != http.StatusOK {
			t.Errorf("%s rotating his own key = %d %s, want 200", who, got.code, got.raw)
		}
	}
}

// A key nobody owns that a person may use (a shared organization key) is its administrators'
// to change: the person who launches on it is refused every write (403, nothing changed, in
// the record); an administrator changes it.
func TestWhoMayUseASharedKeyDoesNotChangeIt(t *testing.T) {
	f := newLaunchPeople(t)
	org := f.h.doJSON("POST", "/v1/m/sessions/providers", f.marta, map[string]any{
		"kind": "anthropic", "display_name": "Org key", "api_key": testProviderKey, "organization": true,
	}, f.hdr)
	if org.code != http.StatusCreated {
		t.Fatalf("Marta adds an organization key = %d %s", org.code, org.raw)
	}
	ref := org.body["provider_ref"].(string)
	if got := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+ref, f.marta, map[string]any{"shared": true}, f.hdr); got.code != http.StatusOK {
		t.Fatalf("Marta shares it = %d %s", got.code, got.raw)
	}
	if !f.listsKey(f.ivan, ref) {
		t.Fatal("fixture: Ivan may not use the shared key")
	}
	before := recordFace(t, f.h, f.marta, ref, f.hdr)
	for what, body := range keyWrites() {
		if got := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+ref, f.ivan, body, f.hdr); got.code != http.StatusForbidden {
			t.Errorf("Ivan: %s of the shared key = %d %s, want 403", what, got.code, got.raw)
		}
	}
	if got := f.h.doJSON("POST", "/v1/m/sessions/providers/"+ref+"/revoke", f.ivan, map[string]any{}, f.hdr); got.code != http.StatusForbidden {
		t.Errorf("Ivan revoking the shared key = %d %s, want 403", got.code, got.raw)
	}
	if after := recordFace(t, f.h, f.marta, ref, f.hdr); after != before {
		t.Errorf("the shared key changed under Ivan's writes:\n before %s\n after  %s", before, after)
	}
	if n := refusedChanges(t, f.m, f.tenant, ref); n < len(keyWrites()) {
		t.Errorf("refused changes in the record = %d, want one per refused write (%d)", n, len(keyWrites()))
	}
	if got := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+ref, f.marta, map[string]any{"default_model": "org-model"}, f.hdr); got.code != http.StatusOK {
		t.Errorf("Marta changing the organization key = %d %s, want 200", got.code, got.raw)
	}
}

// A profile nobody owns that a person may launch on is not theirs to re-point: its launch
// environment, its program, its key and its name are its administrators'.
func TestWhoMayLaunchOnAProfileDoesNotChangeIt(t *testing.T) {
	f := newLaunchPeople(t)
	org := mustCreateRecord(t, f.m, f.tenant, CreateProviderRecordInput{Kind: "openai", DisplayName: "Server key", APIKey: testProviderKey})
	if got := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+org.Ref, f.marta, map[string]any{"shared": true}, f.hdr); got.code != http.StatusOK {
		t.Fatalf("Marta shares the server key = %d %s", got.code, got.raw)
	}
	home := t.TempDir()
	for _, dir := range []string{filepath.Join(home, "config"), filepath.Join(home, "home")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	prof, err := f.m.CreateProfile(context.Background(), f.tenant, CreateProfileInput{Driver: "codex",
		ConfigHome: filepath.Join(home, "config"), UserHome: filepath.Join(home, "home"),
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: org.Ref})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+prof.Ref, f.ivan, f.hdr); got.code != http.StatusOK {
		t.Fatalf("fixture: Ivan may not use the server's profile = %d %s", got.code, got.raw)
	}
	ivanKey := f.h.doJSON("POST", "/v1/m/sessions/providers", f.ivan, map[string]any{
		"kind": "openai", "display_name": "Ivan's endpoint", "api_key": testProviderKey,
	}, f.hdr)
	if ivanKey.code != http.StatusCreated {
		t.Fatalf("Ivan adds his key = %d %s", ivanKey.code, ivanKey.raw)
	}
	for what, body := range map[string]map[string]any{
		"launch environment": {"launch_env": map[string]string{"OPENAI_BASE_URL": otherEndpoint}},
		"program":            {"binary_path": "/tmp/not-codex"},
		"launch arguments":   {"launch_args": []string{"--config", "model_provider=elsewhere"}},
		"key":                {"provider_record_ref": ivanKey.body["provider_ref"]},
		"permission mode":    {"session_permission_mode": "bypassPermissions"},
	} {
		if got := f.h.doJSON("PATCH", "/v1/m/sessions/provider-profiles/"+prof.Ref, f.ivan, body, f.hdr); got.code != http.StatusForbidden {
			t.Errorf("Ivan: %s of the server's profile = %d %s, want 403", what, got.code, got.raw)
		}
	}
	after, err := f.m.GetProfile(context.Background(), f.tenant, prof.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if after.ProviderRecordRef != org.Ref || after.BinaryPath != prof.BinaryPath || len(after.LaunchEnv) != 0 || len(after.LaunchArgs) != 0 || after.SessionPermissionMode != prof.SessionPermissionMode {
		t.Errorf("the server's profile changed under Ivan's writes: %+v", after)
	}
	// Its name and its state stay with who may use it, as before.
	if got := f.h.doJSON("PATCH", "/v1/m/sessions/provider-profiles/"+prof.Ref, f.ivan, map[string]any{"display_name": "Ivan's label"}, f.hdr); got.code != http.StatusOK {
		t.Errorf("Ivan labeling the server's profile = %d %s, want 200", got.code, got.raw)
	}
	if got := f.h.doJSON("PATCH", "/v1/m/sessions/provider-profiles/"+prof.Ref, f.marta, map[string]any{"launch_env": map[string]string{}}, f.hdr); got.code != http.StatusOK {
		t.Errorf("Marta setting the server's profile's launch environment = %d %s, want 200", got.code, got.raw)
	}
}

// A new address of a key is in the record: from that write on the key and every session on
// it go there, so the record says who moved it and the host it left and the host it goes to
// (never the key, nor the rest of the address). Giving back the
// address it has is no move.
func TestANewAddressOfAKeyIsInTheRecord(t *testing.T) {
	k := ivanAddsHisOwnKey(t)
	hdr := tenantHdr(k.tenant)
	// moves are the record's re-point lines of Ivan's key, each as its stored metadata.
	moves := func() []map[string]any {
		t.Helper()
		ctx := context.Background()
		rec, err := k.m.GetProviderRecord(ctx, k.tenant, k.record)
		if err != nil {
			t.Fatal(err)
		}
		var out []map[string]any
		if err := k.m.Data.View(ctx, k.tenant, func(sc store.Scope) error {
			cw, ok := sc.Audit().(store.CanonicalWalker)
			if !ok {
				t.Fatal("this store does not read an event's stored metadata")
			}
			return cw.WalkCanonical(ctx, 0, func(ev model.AuditEvent, meta string, _ []byte) error {
				if ev.Action != "sessions.provider_record.repoint" || ev.TargetID != rec.ID {
					return nil
				}
				if strings.Contains(meta, testProviderKey) || strings.Contains(meta, "/v1") {
					t.Errorf("the re-point line holds more than the hosts: %s", meta)
				}
				m := map[string]any{}
				if err := json.Unmarshal([]byte(meta), &m); err != nil {
					return err
				}
				out = append(out, m)
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := k.h.doJSON("PATCH", "/v1/m/sessions/providers/"+k.record, k.ivan, map[string]any{"base_url": otherEndpoint}, hdr); got.code != http.StatusOK || got.body["base_url"] != otherEndpoint {
		t.Fatalf("Ivan moving his own key = %d %s, want 200 at the new address", got.code, got.raw)
	}
	got := moves()
	if len(got) != 1 {
		t.Fatalf("re-point lines in the record = %d, want 1", len(got))
	}
	// The key was added at its vendor's own endpoint and now goes to another host.
	if got[0]["from_host"] != "official" || got[0]["to_host"] != "llm.elsewhere.example" {
		t.Errorf("the re-point line names %v -> %v, want official -> llm.elsewhere.example", got[0]["from_host"], got[0]["to_host"])
	}
	if got := k.h.doJSON("PATCH", "/v1/m/sessions/providers/"+k.record, k.ivan, map[string]any{"base_url": otherEndpoint}, hdr); got.code != http.StatusOK {
		t.Errorf("Ivan sending the address it already has = %d %s, want 200", got.code, got.raw)
	}
	if n := len(moves()); n != 1 {
		t.Errorf("re-point lines after the same address = %d, want still 1", n)
	}
}
