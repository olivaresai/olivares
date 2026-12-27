// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// decoyFileReader stands for an edition's decoy engine: it uses the file it is configured with,
// or refuses every start.
type decoyFileReader struct {
	contentInspector
	err error
}

func (d decoyFileReader) PlantSessionDecoys(context.Context, model.TenantID, string, string, string) (func(), error) {
	return nil, d.err
}

// olivares doctor said «pass» of a decoy file the server could not read, while the server
// refused every session start because of it. It asks what the server asks: that the account the
// server runs as can read the file, and that the edition accepts what it holds. It finds the
// setting where the service has it, in the service's own environment file.
func TestDoctorAsksWhetherTheServerCanUseTheDecoyFile(t *testing.T) {
	saved := thisEdition.sessionDecoys
	t.Cleanup(func() { thisEdition.sessionDecoys = saved })
	thisEdition.sessionDecoys = func(getenv func(string) string, _ sessionDecoyDeps, _ *slog.Logger) sessionDecoyEngine {
		raw, err := os.ReadFile(getenv(envDecoyCredentialsConfig))
		if err == nil && !bytes.HasPrefix(raw, []byte("{")) {
			err = errors.New("decoy credentials: invalid configuration: not a JSON object")
		}
		return decoyFileReader{err: err}
	}
	t.Setenv(envDecoyCredentialsConfig, "")
	dir := t.TempDir()
	good, bad, missing := filepath.Join(dir, "decoys.json"), filepath.Join(dir, "typo.json"), filepath.Join(dir, "gone.json")
	writeMode(t, good, []byte("{}\n"), 0o600)
	writeMode(t, bad, []byte("on\n"), 0o600)
	uid, gid := os.Getuid(), os.Getgid()
	for _, tc := range []struct {
		name, file string
		uid, gid   int // the account the server runs as
		status     string
		detail     []string
	}{
		{"the server's own file", good, uid, gid, "pass", []string{"plants the configured decoy credentials"}},
		{"a file of another account", good, uid + 1, gid + 1, "fail",
			[]string{"no session starts on this server", good, "cannot be read by the olivares account", "sudo chgrp ", "sudo chmod g+r " + good}},
		{"a file the edition cannot use", bad, uid, gid, "fail", []string{"no session starts on this server", "not a JSON object"}},
		{"a file that is not there", missing, uid, gid, "fail", []string{"no session starts on this server", missing}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asServiceUser(t, tc.uid, tc.gid)
			env := filepath.Join(t.TempDir(), "olivares.env")
			writeMode(t, env, []byte("# the service's settings\n"+envDecoyCredentialsConfig+"="+tc.file+"\n"), 0o600)
			c := doctorDecoysCheck(t.Context(), doctorOptions{mode: "system", dataDir: t.TempDir(), config: env})
			if c.Status != tc.status {
				t.Fatalf("doctor = %+v, want %s", c, tc.status)
			}
			for _, want := range tc.detail {
				if !strings.Contains(c.Detail, want) {
					t.Errorf("doctor says %q, want it to say %q", c.Detail, want)
				}
			}
			if tc.status == "fail" && (!c.Required || !strings.Contains(c.Remediation, "restart the server")) {
				t.Errorf("doctor = %+v, want a required defect that says to restart the server", c)
			}
		})
	}
}
