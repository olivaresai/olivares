// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func runSecrets(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := newSecretsCmd()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	prepareCompositionTestBoot(t)
	err := cmd.Execute()
	return out.String(), err
}

func TestSecretsListTextAndJSON(t *testing.T) {
	dir := initialisedDataDir(t)

	textOut, err := runSecrets(t, "ls", "--data-dir", dir)
	if err != nil {
		t.Fatalf("secrets ls text: %v\n%s", err, textOut)
	}
	if textOut != "no secrets stored\n" {
		t.Fatalf("secrets text output changed: %q", textOut)
	}

	jsonOut, err := runSecrets(t, "ls", "--data-dir", dir, "--format", "json")
	if err != nil {
		t.Fatalf("secrets ls json: %v\n%s", err, jsonOut)
	}
	var items []secretListItem
	if err := json.Unmarshal([]byte(jsonOut), &items); err != nil {
		t.Fatalf("secrets JSON is invalid: %v\n%s", err, jsonOut)
	}
	if len(items) != 0 {
		t.Fatalf("secrets JSON = %#v, want an empty list", items)
	}
}

func TestSecretsCLIRefusesReservedVaultPrefixInDeploymentStore(t *testing.T) {
	dir := initialisedDataDir(t)
	reserved := "vault/" + model.NewID().String() + "/cli-walkaround"

	// CLI `secrets put` must refuse reserved vault/<id>/... names in the deployment store.
	if out, err := runSecrets(t, "put", "--data-dir", dir, "--name", reserved,
		"--value", "cli-global-value-0006", "--actor", "ops@example.com", "--reason", "refusal-check"); err == nil {
		t.Fatalf("secrets put %s unexpectedly succeeded:\n%s", reserved, out)
	} else if !strings.Contains(err.Error(), "vault/<id>/...") {
		t.Fatalf("secrets put %s err = %v, want reserved vault prefix error", reserved, err)
	}

	// CLI `secrets rotate` must also refuse reserved vault/<id>/... names.
	if out, err := runSecrets(t, "rotate", "--data-dir", dir, "--name", reserved,
		"--value", "cli-global-value-0007", "--actor", "ops@example.com", "--reason", "refusal-check"); err == nil {
		t.Fatalf("secrets rotate %s unexpectedly succeeded:\n%s", reserved, out)
	} else if !strings.Contains(err.Error(), "vault/<id>/...") {
		t.Fatalf("secrets rotate %s err = %v, want reserved vault prefix error", reserved, err)
	}

	// Legacy global operator reference `vault/token` remains allowed for put and rotate.
	if out, err := runSecrets(t, "put", "--data-dir", dir, "--name", "vault/token",
		"--value", "cli-global-value-0008", "--actor", "ops@example.com", "--reason", "legacy-check"); err != nil {
		t.Fatalf("secrets put vault/token: %v\n%s", err, out)
	}
	if out, err := runSecrets(t, "rotate", "--data-dir", dir, "--name", "vault/token",
		"--value", "cli-global-value-0009", "--actor", "ops@example.com", "--reason", "legacy-check"); err != nil {
		t.Fatalf("secrets rotate vault/token: %v\n%s", err, out)
	}

	// A pre-existing legacy row seeded in the store remains listable and deletable via CLI,
	// while `secrets rotate` refuses to overwrite it.
	legacy := "vault/" + model.NewID().String() + "/legacy"
	seedCmd := &cobra.Command{}
	seedCmd.SetContext(t.Context())
	prepareCompositionTestBoot(t)
	eng, err := auditBoot(seedCmd, dir, "", "")
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	if err := eng.store.AuthMutate(t.Context(), func(as store.AuthScope) error {
		_, cerr := as.Secrets().Create(t.Context(), model.SecretEntry{
			Scope: auth.GlobalSecretScope, Name: legacy, Hint: "legacy-hint",
			ValueSealed: "synthetic-legacy-ciphertext",
		})
		return cerr
	}); err != nil {
		_ = eng.Close()
		t.Fatalf("seed legacy row: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("close sqlite store: %v", err)
	}

	lsOut, err := runSecrets(t, "ls", "--data-dir", dir, "--format", "json")
	if err != nil {
		t.Fatalf("secrets ls: %v\n%s", err, lsOut)
	}
	if !strings.Contains(lsOut, legacy) {
		t.Fatalf("secrets ls did not list pre-existing legacy row %s:\n%s", legacy, lsOut)
	}
	if out, err := runSecrets(t, "rotate", "--data-dir", dir, "--name", legacy,
		"--value", "cli-global-value-0010", "--actor", "ops@example.com", "--reason", "refusal-check"); err == nil {
		t.Fatalf("secrets rotate on legacy %s unexpectedly succeeded:\n%s", legacy, out)
	}
	if out, err := runSecrets(t, "rm", "--data-dir", dir, "--name", legacy,
		"--yes", "--actor", "ops@example.com", "--reason", "cleanup-legacy"); err != nil {
		t.Fatalf("secrets rm legacy %s: %v\n%s", legacy, err, out)
	}
}

func TestSecretsGrantsAcceptsDepartmentSubject(t *testing.T) {
	const (
		registeredID = "0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b99"
		deptID       = "0190f3a2-7c1e-7b7a-9a52-3f6d1c0e8b13"
	)
	type seenReq struct {
		method string
		path   string
		body   map[string]string
	}
	var seen []seenReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/m/governance/session-secrets":
			_, _ = w.Write([]byte(`{"items":[{"id":"` + registeredID + `","secret":"env/facturas","env":"FACTURAS_TOKEN","host":"https://facturas.example"}]}`))
		case r.Method == http.MethodPut && r.URL.Path == "/v1/m/governance/session-secrets/"+registeredID+"/grants":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			seen = append(seen, seenReq{method: r.Method, path: r.URL.Path, body: body})
			_, _ = w.Write([]byte(`{"id":"` + registeredID + `","secret":"env/facturas","env":"FACTURAS_TOKEN","host":"https://facturas.example","grants":[{"subject_kind":"department","subject_ref":"` + deptID + `"}]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/m/governance/session-secrets/"+registeredID+"/grants":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			seen = append(seen, seenReq{method: r.Method, path: r.URL.Path, body: body})
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	base := []string{"--server", srv.URL, "--token", "stub-token", "--tenant", "tenant-a"}
	out, stderr, err := execRoot(t, append([]string{"secrets", "grants", "add", "env/facturas", "--department", deptID}, base...)...)
	if err != nil {
		t.Fatalf("secrets grants add --department: %v stderr=%q", err, stderr)
	}
	if !strings.Contains(out, "department "+deptID) {
		t.Errorf("add output = %q, want department %s", out, deptID)
	}
	if len(seen) != 1 || seen[0].body["subject_kind"] != "department" || seen[0].body["subject_ref"] != deptID {
		t.Fatalf("add request = %+v, want subject_kind=department subject_ref=%s", seen, deptID)
	}

	out, stderr, err = execRoot(t, append([]string{"secrets", "grants", "rm", "env/facturas", "--department", deptID}, base...)...)
	if err != nil {
		t.Fatalf("secrets grants rm --department: %v stderr=%q", err, stderr)
	}
	if !strings.Contains(out, "department "+deptID) {
		t.Errorf("rm output = %q, want department %s", out, deptID)
	}
	if len(seen) != 2 || seen[1].method != http.MethodDelete || seen[1].body["subject_kind"] != "department" || seen[1].body["subject_ref"] != deptID {
		t.Fatalf("rm request = %+v, want DELETE subject_kind=department subject_ref=%s", seen, deptID)
	}

	// Mutually exclusive subject flags must fail with exitcode.Usage.
	_, _, err = execRoot(t, append([]string{"secrets", "grants", "add", "env/facturas", "--department", deptID, "--group", deptID}, base...)...)
	if exitcode.From(err) != exitcode.Usage {
		t.Errorf("combining --department and --group: err=%v (exit %d), want exit %d", err, exitcode.From(err), exitcode.Usage)
	}
}
