// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/dr"
)

// drRecordEngine stands for the engine serving a data directory, with the record route's gate: a
// superadmin's credential passes (the session of a superadmin, a --superadmin token, the local
// operator's), an organization's credential of any role is refused 403 with the engine's words, and a
// revoked one 401. An admitted request without a bundle is answered 400 and records nothing. While
// standsBy it answers as a server does when another one of its database leads.
type drRecordEngine struct {
	srv      *httptest.Server
	dataDir  string
	origin   string
	standsBy atomic.Bool
	mu       sync.Mutex
	recorded int
	probes   int
	requests int
}

var drRecordSuperadmins = map[string]bool{"olvs_superadmin-session": true, "olvt_superadmin-token": true, "olvo_local-operator": true}

func newDRRecordEngine(t *testing.T) *drRecordEngine {
	t.Helper()
	e := &drRecordEngine{}
	e.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/readyz" {
			if e.standsBy.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"status":"standby","store":"up","leader":false}`))
			}
			return
		}
		e.mu.Lock()
		e.requests++
		e.mu.Unlock()
		if r.URL.Path != drBackupRecordPath || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		switch {
		case bearer == "" || bearer == "olvt_revoked":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"unauthenticated","message":"authentication required"}}`))
			return
		case !drRecordSuperadmins[bearer]:
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"This needs the \"system:admin\" permission across the whole server, which only a superadmin holds."}}`))
			return
		}
		if e.standsBy.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"not_leader","message":"this node is not the active writer; retry against the leader"}}`))
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		e.mu.Lock()
		defer e.mu.Unlock()
		if body["bundle"] == nil {
			e.probes++
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":"bad_request","message":"bundle must be the backup's file name"}}`))
			return
		}
		e.recorded++
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"seq":42}`))
	}))
	t.Cleanup(e.srv.Close)
	e.dataDir = t.TempDir()
	if err := os.Chmod(e.dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(e.srv.URL)
	e.origin = "https://" + u.Host
	if err := writeConsoleState(e.dataDir, consoleState{Version: 1, Listen: u.Host}); err != nil {
		t.Fatal(err)
	}
	crt := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: e.srv.Certificate().Raw})
	if err := os.WriteFile(filepath.Join(e.dataDir, tlsCertFile), crt, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_DATA_DIR", e.dataDir)
	t.Setenv("OLIVARES_CLI_CONFIG", filepath.Join(t.TempDir(), "config.yaml"))
	t.Setenv("OLIVARES_SERVER_URL", "")
	t.Setenv("OLIVARES_TOKEN", "")
	t.Setenv("OLIVARES_TENANT", "")
	t.Setenv("SUDO_USER", "")
	return e
}

func (e *drRecordEngine) counts() (requests, recorded int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.requests, e.recorded
}

// signIn saves a sign-in to the engine, as `olivares login` on its host does.
func (e *drRecordEngine) signIn(t *testing.T, token string) {
	t.Helper()
	path, err := cliConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	cfg := cliConfig{CurrentContext: "local", Contexts: []cliContext{{Name: "local", Server: e.origin, Token: token, CACert: filepath.Join(e.dataDir, tlsCertFile)}}}
	if err := writeCLIConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
}

// Every credential `olivares dr backup` can reach a running engine with, and what it gets: accepted or
// refused, when (before the backup reads anything, or at its entry), and the words. Measured on
// Community 1.0.1 (AlmaLinux 10): signed out, the refusal named `olivares login` or --token-file and not
// what they must carry; an owner's organization token, which that pointed to, was refused only after
// the whole bundle was built (exit 3, 34 s), with other words. No refusal is weakened: what the engine
// refused it still refuses, now before the backup runs.
func TestDRBackupCredentialPathsAreSettledBeforeTheBackupRuns(t *testing.T) {
	type outcome int
	const (
		accepted outcome = iota
		refusedBefore
	)
	for _, tc := range []struct {
		name      string
		session   string // a saved sign-in
		tokenFile string // --token-file
		operator  bool   // the account that owns the data directory, with the engine's credential for it
		want      outcome
		code      int
		probed    bool // the engine was asked before the backup ran
	}{
		{name: "signed in as a superadmin", session: "olvs_superadmin-session", want: accepted, probed: true},
		{name: "signed in as an organization administrator", session: "olvs_admin-session", want: refusedBefore, code: exitcode.Auth, probed: true},
		{name: "token-file owner of an organization", tokenFile: "olvt_owner-token", want: refusedBefore, code: exitcode.Auth, probed: true},
		{name: "token-file viewer of an organization", tokenFile: "olvt_viewer-token", want: refusedBefore, code: exitcode.Auth, probed: true},
		{name: "token-file superadmin", tokenFile: "olvt_superadmin-token", want: accepted, probed: true},
		{name: "token-file revoked", tokenFile: "olvt_revoked", want: refusedBefore, code: exitcode.Auth, probed: true},
		{name: "the service account", operator: true, want: accepted, probed: true},
		{name: "root signed out", want: refusedBefore, code: exitcode.Err, probed: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newDRRecordEngine(t)
			restore := drBackupEngineAccount
			drBackupEngineAccount = func(string) string { return "olivares" }
			t.Cleanup(func() { drBackupEngineAccount = restore })
			if tc.session != "" {
				e.signIn(t, tc.session)
			}
			if tc.operator {
				if err := os.WriteFile(filepath.Join(e.dataDir, localOperatorTokenFile), []byte("olvo_local-operator tenant-a\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var args []string
			if tc.tokenFile != "" {
				f := filepath.Join(t.TempDir(), "token")
				if err := os.WriteFile(f, []byte(tc.tokenFile+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				args = append(args, "--token-file", f)
			}
			cmd := &cobra.Command{Use: "backup"}
			flags := &authClientFlags{}
			flags.addPersistent(cmd)
			if err := cmd.ParseFlags(args); err != nil {
				t.Fatal(err)
			}
			cmd.SetContext(context.Background())
			cmd.SetErr(new(strings.Builder))

			record, err := prepareDRBackupRecord(cmd, flags, e.dataDir, drFlags{engineKind: "sqlite"})
			requests, recorded := e.counts()
			if tc.probed != (requests > 0) {
				t.Fatalf("asked the engine before the backup: %d requests, err %v, want asked=%v", requests, err, tc.probed)
			}
			switch tc.want {
			case accepted:
				if err != nil {
					t.Fatalf("a credential the engine records the backup for was refused: %v", err)
				}
				if recorded != 0 {
					t.Fatal("the check before the backup recorded an entry")
				}
				if err := record(cmd, "/var/backups/olivares/a.drbundle", dr.Masking{}); err != nil {
					t.Fatalf("the entry was refused after the check passed: %v", err)
				}
				if _, recorded = e.counts(); recorded != 1 {
					t.Fatalf("entries recorded = %d, want 1", recorded)
				}
			case refusedBefore:
				if err == nil {
					t.Fatal("a credential the engine refuses was accepted before the backup ran")
				}
				if got := exitcode.From(err); got != tc.code {
					t.Fatalf("exit %d, want %d: %v", got, tc.code, err)
				}
				msg := err.Error()
				for _, want := range []string{
					"backup refused, no bundle was published",
					"it is recorded for a superadmin: run `olivares login` and sign in as a superadmin",
					"--token-file with a superadmin's API token, from `olivares tokens issue --superadmin --name <name>`",
					"or run the backup as olivares, the account that runs the engine: `sudo -u olivares olivares dr backup …`",
				} {
					if !strings.Contains(msg, want) {
						t.Fatalf("the refusal does not name what works (%q):\n%s", want, msg)
					}
				}
				if tc.code == exitcode.Auth && !strings.Contains(msg, "refuses the credential the CLI reaches it with") {
					t.Fatalf("the refusal does not say the engine refuses this credential:\n%s", msg)
				}
				if recorded != 0 {
					t.Fatal("a refused credential recorded an entry")
				}
			}
		})
	}
}

// A credential refused at the entry itself (it changed while the backup ran) gets the words of the
// refusal before the backup, and its exit code.
func TestDRBackupEntryRefusalHasTheWordsOfTheRefusalBefore(t *testing.T) {
	e := newDRRecordEngine(t)
	restore := drBackupEngineAccount
	drBackupEngineAccount = func(string) string { return "" }
	t.Cleanup(func() { drBackupEngineAccount = restore })
	e.signIn(t, "olvs_superadmin-session")
	cmd := &cobra.Command{Use: "backup"}
	flags := &authClientFlags{}
	flags.addPersistent(cmd)
	if err := cmd.ParseFlags(nil); err != nil {
		t.Fatal(err)
	}
	cmd.SetContext(context.Background())
	record, err := prepareDRBackupRecord(cmd, flags, e.dataDir, drFlags{engineKind: "sqlite"})
	if err != nil {
		t.Fatal(err)
	}
	e.signIn(t, "olvs_admin-session")
	atEntry := record(cmd, "/var/backups/olivares/a.drbundle", dr.Masking{})
	before := drBackupCredentialAdmitted(cmd, flags, e.dataDir, e.origin)
	if atEntry == nil || before == nil || atEntry.Error() != before.Error() || exitcode.From(atEntry) != exitcode.Auth {
		t.Fatalf("at the entry: %v\nbefore: %v\nwant the same refusal, exit 3", atEntry, before)
	}
}

// A server that stands by records nothing and signs nobody in. A backup taken beside one asks for no
// credential and writes its entry itself; so does one whose server lost the lead while it ran.
func TestDRBackupBesideAServerThatStandsByWritesItsEntryItself(t *testing.T) {
	for _, tc := range []struct {
		name     string
		standsBy bool // from the start
	}{{"it stands by", true}, {"it loses the lead while the backup runs", false}} {
		t.Run(tc.name, func(t *testing.T) {
			e := newDRRecordEngine(t)
			seedDataDir(t, e.dataDir)
			e.standsBy.Store(tc.standsBy)
			if !tc.standsBy {
				e.signIn(t, "olvs_superadmin-session")
			}
			cmd := &cobra.Command{Use: "backup"}
			flags := &authClientFlags{}
			flags.addPersistent(cmd)
			if err := cmd.ParseFlags(nil); err != nil {
				t.Fatal(err)
			}
			cmd.SetContext(context.Background())
			prepareCompositionTestBoot(t)
			record, err := prepareDRBackupRecord(cmd, flags, e.dataDir, drFlags{engineKind: "sqlite"})
			if err != nil {
				t.Fatalf("the backup was refused before it ran: %v", err)
			}
			e.standsBy.Store(true)
			if err := record(cmd, "/var/backups/olivares/a.drbundle", dr.Masking{SecretValuesRead: 2}); err != nil {
				t.Fatalf("the backup's entry was not written: %v", err)
			}
			if _, recorded := e.counts(); recorded != 0 {
				t.Fatalf("the server that stands by recorded %d entries", recorded)
			}
			entries := drBackupCreatedEntries(t, e.dataDir)
			if len(entries) != 1 || entries[0]["bundle"] != "a.drbundle" || entries[0]["secret_values_read"] != float64(2) {
				t.Fatalf("the ledger holds %v, want the entry of this backup", entries)
			}
		})
	}
}
