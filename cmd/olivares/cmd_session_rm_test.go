// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSessionRemoveTakesALaunchThatNeverStarted is J7 on refresh 06: a launch whose
// approval was rejected is "declined" (or "expired" when nobody decided), and `session
// rm` said "Stop it first", which a session that never started cannot do. The engine
// cleans up declined and expired runs like stopped and failed ones.
func TestSessionRemoveTakesALaunchThatNeverStarted(t *testing.T) {
	f := newFakeSessionEngine(t)
	f.runs = []map[string]any{
		{"run_ref": "r1", "name": "hr", "state": "declined", "provider_driver": "claude"},
		{"run_ref": "r2", "name": "ops", "state": "expired", "provider_driver": "claude"},
	}
	for _, name := range []string{"hr", "ops"} {
		out, errb, err := execSessionCLI(t, nil, append([]string{"session", "rm", name}, sessionCreds(f.URL)...)...)
		if err != nil || strings.TrimSpace(out) != "Removed "+name+"." {
			t.Fatalf("rm %s: out=%q err=%v stderr=%q", name, out, err, errb)
		}
	}
}

// TestSessionRemoveSaysTheHomeItLeft: when the engine deleted a session but left the home of its
// own on disk (it lies under no folder the server can prove, or it could not be removed), `session
// rm` succeeds and says where that home is and why it was left, in text and in JSON.
func TestSessionRemoveSaysTheHomeItLeft(t *testing.T) {
	f := newFakeSessionEngine(t)
	f.runs = []map[string]any{{"run_ref": "r1", "name": "hr", "state": "cleaned", "provider_driver": "claude"}}
	const home = "/srv/homes/p1/sessions/r1"
	const reason = "it is under no folder this server can prove holds it (the provider profile was deleted, or the home it names was changed, since the session started), so it was left as it is"
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == sessionRunsPath+"/r1" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"deleted": true, "home_left": map[string]any{"path": home, "reason": reason}})
			return
		}
		f.serve(w, r)
	}))
	t.Cleanup(engine.Close)

	out, errb, err := execSessionCLI(t, nil, append([]string{"session", "rm", "hr"}, sessionCreds(engine.URL)...)...)
	if err != nil || out != "Removed hr.\nIts tool's own home was left on disk at "+home+": "+reason+".\n" {
		t.Fatalf("rm: out=%q err=%v stderr=%q", out, err, errb)
	}
	out, errb, err = execSessionCLI(t, nil, append([]string{"session", "rm", "hr", "-o", "json"}, sessionCreds(engine.URL)...)...)
	var got struct {
		Deleted  bool `json:"deleted"`
		HomeLeft struct {
			Path   string `json:"path"`
			Reason string `json:"reason"`
		} `json:"home_left"`
	}
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || !got.Deleted || got.HomeLeft.Path != home || got.HomeLeft.Reason != reason {
		t.Fatalf("rm -o json: out=%q err=%v stderr=%q", out, err, errb)
	}

	// Non-admin answer omits home_left.path while keeping home_left.reason.
	nonAdminEngine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == sessionRunsPath+"/r1" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"deleted": true, "home_left": map[string]any{"reason": reason}})
			return
		}
		f.serve(w, r)
	}))
	t.Cleanup(nonAdminEngine.Close)

	out, errb, err = execSessionCLI(t, nil, append([]string{"session", "rm", "hr"}, sessionCreds(nonAdminEngine.URL)...)...)
	if err != nil || out != "Removed hr.\nIts tool's own home was left on disk: "+reason+".\n" {
		t.Fatalf("non-admin rm: out=%q err=%v stderr=%q", out, err, errb)
	}
	out, errb, err = execSessionCLI(t, nil, append([]string{"session", "rm", "hr", "-o", "json"}, sessionCreds(nonAdminEngine.URL)...)...)
	var nonAdminGot map[string]any
	if err != nil || json.Unmarshal([]byte(out), &nonAdminGot) != nil {
		t.Fatalf("non-admin rm -o json: out=%q err=%v stderr=%q", out, err, errb)
	}
	hl, ok := nonAdminGot["home_left"].(map[string]any)
	if !ok || hl["reason"] != reason {
		t.Fatalf("non-admin rm -o json home_left = %+v, want reason %q", hl, reason)
	}
	if _, hasPath := hl["path"]; hasPath {
		t.Fatalf("non-admin rm -o json included path: %s", out)
	}
}
