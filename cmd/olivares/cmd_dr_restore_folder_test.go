// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/model"
)

// With the engine stopped, `dr restore-folder` brings back a deleted file into a new subfolder,
// changes nothing else, and leaves one entry that says which backup, which folder and who.
func TestDRRestoreFolderCopiesBesideWhatIsThere(t *testing.T) {
	f := newSingleFolderFixture(t)
	doc := filepath.Join(f.alpha, "doc.txt")
	if err := os.Remove(doc); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(f.alpha, "today.txt")
	if err := os.WriteFile(kept, []byte("written since\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, error) {
		return runDR(t, append([]string{"restore-folder", "--in", f.bundle, "--data-dir", f.dataDir, "--passphrase-file", f.pass}, args...)...)
	}

	out, err := run("--folder", "alpha")
	if err != nil {
		t.Fatalf("restore-folder: %v\n%s", err, out)
	}
	copies, err := filepath.Glob(filepath.Join(f.alpha, "restored-*"))
	if err != nil || len(copies) != 1 || !strings.Contains(out, filepath.Base(copies[0])) {
		t.Fatalf("the copies are %v (%v); output %s", copies, err, out)
	}
	if got, err := os.ReadFile(filepath.Join(copies[0], "doc.txt")); err != nil || string(got) != "alpha backup v1\n" {
		t.Fatalf("the copy holds %q, %v", got, err)
	}
	if got, _ := os.ReadFile(kept); string(got) != "written since\n" {
		t.Errorf("the restore changed what was there: %q", got)
	}
	if _, err := os.Stat(doc); !os.IsNotExist(err) {
		t.Errorf("the restore wrote outside its subfolder: %v", err)
	}
	if left, _ := os.ReadDir(f.beta); len(left) != 1 {
		t.Errorf("the restore touched another folder: %v", left)
	}
	entries := systemLedgerEntries(t, f.dataDir, "dr.folder.restored")
	if len(entries) != 1 || entries[0]["backup"] != filepath.Base(f.bundle) || entries[0]["workspace_ref"] != "alpha" ||
		entries[0]["folder"] != f.alpha || entries[0]["path"] != filepath.Base(copies[0]) || entries[0]["actor_subject"] == nil {
		t.Fatalf("the ledger holds %v", entries)
	}
	if out, err := runCLI(t, "audit", "verify", "--data-dir", f.dataDir, "--tenant", model.SystemTenantID.String()); err != nil {
		t.Fatalf("audit verify after the restore: %v\n%s", err, out)
	}

	for name, c := range map[string]struct {
		args []string
		code int
	}{
		"out of the folder":  {[]string{"--folder", "alpha", "--to", "../beta/x"}, exitcode.Usage},
		"over what is there": {[]string{"--folder", "alpha", "--to", "today.txt"}, exitcode.Conflict},
		"no such folder":     {[]string{"--folder", "gamma"}, exitcode.NotFound},
	} {
		if out, err := run(c.args...); err == nil || exitcode.From(err) != c.code {
			t.Errorf("%s: %v (exit %d), want exit %d\n%s", name, err, exitcode.From(err), c.code, out)
		}
	}
	if n := len(systemLedgerEntries(t, f.dataDir, "dr.folder.restored")); n != 1 {
		t.Errorf("a refused restore was recorded: %d entries", n)
	}
}

// Through a running engine the engine makes the copy: the command names the backup, sends the
// passphrase in the body and prints the answer.
func TestDRRestoreFolderThroughTheEngine(t *testing.T) {
	var restores []map[string]any
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/m/sessions/workspaces/ws_docs/backups":
			_ = json.NewEncoder(w).Encode(map[string]any{"can_restore": true, "items": []any{
				map[string]any{"backup": "nightly.drbundle", "created_at": "2026-07-01T02:00:00Z", "files": 1, "size_bytes": 9}}})
		case "POST /v1/m/sessions/workspaces/ws_docs/restore":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			restores = append(restores, body)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"workspace_ref": "ws_docs", "backup": "nightly.drbundle", "path": "restored-20260702",
				"files": 1, "size_bytes": 9, "links_left_out": 1, "links": []any{map[string]any{"path": "cfg", "target": "/etc"}}, "entries_left_out": 0})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "not_found", "message": "not found"}})
		}
	}))
	defer srv.Close()
	pass := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pass, []byte("a strong DR passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, string, error) {
		return execRoot(t, append([]string{"dr", "restore-folder", "--server", srv.URL, "--token", "olvs_restore-fixture", "--tenant", "tenant-a", "--insecure"}, args...)...)
	}
	out, stderr, err := run("--in", "nightly.drbundle", "--folder", "ws_docs", "--passphrase-file", pass, "-o", "json")
	if err != nil {
		t.Fatalf("restore-folder: %v\n%s", err, stderr)
	}
	var res drFolderCopyResult
	if err := json.Unmarshal([]byte(out), &res); err != nil || res.Path != "restored-20260702" || res.Files != 1 {
		t.Fatalf("output %s (%v)", out, err)
	}
	if !strings.Contains(stderr, "left out the link cfg -> /etc") {
		t.Errorf("the link left out is not named: %q", stderr)
	}
	if len(restores) != 1 || restores[0]["backup"] != "nightly.drbundle" || restores[0]["passphrase"] != "a strong DR passphrase" {
		t.Fatalf("the engine was asked %v", restores)
	}
	if _, _, err := run("--in", "other.drbundle", "--folder", "ws_docs"); exitcode.From(err) != exitcode.NotFound {
		t.Errorf("a backup the engine does not keep: %v", err)
	}
	if _, _, err := run("--in", "nightly.drbundle", "--folder", "ws_of_somebody_else"); exitcode.From(err) != exitcode.NotFound {
		t.Errorf("another person's folder: %v", err)
	}
	if _, _, err := run("--in", "nightly.drbundle", "--folder", "ws_docs", "--kek-key-file", pass); exitcode.From(err) != exitcode.Usage {
		t.Errorf("a key file with a running engine: %v", err)
	}
	if len(restores) != 1 {
		t.Errorf("a refused restore reached the engine: %v", restores)
	}
}
