// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

func writeGrokPEPConfig(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "grokpep.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("OLIVARES_GROK_HOOK_PEP_CONFIG", path)
}

// The SAFE default: an unprovisioned node serves no Grok enforcement surface.
// An agent on that node runs ungoverned AND unobserved —exactly as before
// this existed— instead of half-governed in a way nobody can characterize.
func TestGrokPEPNoMontaNadaSinConfigurar(t *testing.T) {
	t.Setenv("OLIVARES_GROK_HOOK_PEP_CONFIG", "")
	srv, err := buildGrokHookPEPServer(&engine{}, sessions.New(), discardLog())
	if err != nil {
		t.Fatalf("unconfigured cannot be an error: %v", err)
	}
	if srv != nil {
		t.Fatal("unconfigured, nothing is mounted")
	}
}

// ⛔ THE POSITIVE CONTROL CANNOT BE «there was no error». A `(nil, nil)` would pass that assertion and is NOT
// a mount — the sibling documents that an external contrast caught exactly that gap in the
// first version of its test. A SERVER is required here.
func TestGrokPEPRechazaElTenantDeSistemaYMontaConUnoDeNegocio(t *testing.T) {
	writeGrokPEPConfig(t, `{"tenant":"`+model.NewTenantID().String()+`"}`)
	srv, err := buildGrokHookPEPServer(&engine{}, sessions.New(), discardLog())
	if err != nil {
		t.Fatalf("control: a valid business tenant has to mount; got %v", err)
	}
	if srv == nil {
		t.Fatal("control: a valid tenant has to produce a SERVER; a nil is not a mount")
	}

	writeGrokPEPConfig(t, `{"tenant":"`+model.SystemTenantID.String()+`"}`)
	if _, err := buildGrokHookPEPServer(&engine{}, sessions.New(), discardLog()); err == nil {
		t.Error("the reserved system tenant cannot back a governed surface")
	}
}

// Without an identity plane it is NOT mounted: a governed point that cannot attribute its decisions is
// worse than no point, because it produces verdicts that cannot be audited afterwards.
func TestGrokPEPRechazaSinPlanoDeIdentidad(t *testing.T) {
	writeGrokPEPConfig(t, `{"tenant":"`+model.NewTenantID().String()+`"}`)
	if _, err := buildGrokHookPEPServer(&engine{}, nil, discardLog()); err == nil {
		t.Fatal("it cannot be mounted without an identity plane")
	}
}

// ⛔ EACH ENGINE ON ITS OWN SOCKET. The three response dialects differ, and a socket that
// answered several would mean that a wrong configuration receives a response in a
// shape the agent ignores SILENTLY — the exact failure these connectors exist to
// prevent.
func TestGrokPEPUsaSuPropioSocket(t *testing.T) {
	// No `t.Parallel()`: this cell uses `t.Setenv` through the helper, and Go forbids
	// combining them — a test that sets the environment cannot run in parallel with others that
	// read it. The runtime caught it with a panic, which is the right way to say it.
	if defaultGrokHookPEPListen == defaultCodexHookPEPListen {
		t.Fatal("Grok and Codex share a default port")
	}
	// And the configured listen address takes precedence over the default.
	writeGrokPEPConfig(t, `{"tenant":"`+model.NewTenantID().String()+`","listen":"127.0.0.1:9999"}`)
	srv, err := buildGrokHookPEPServer(&engine{}, sessions.New(), discardLog())
	if err != nil || srv == nil {
		t.Fatalf("it had to mount: %v", err)
	}
	if srv.Addr != "127.0.0.1:9999" {
		t.Fatalf("the configured listen address wins, got %q", srv.Addr)
	}
}

// An unreadable configuration makes startup fail CLOSED: half a surface is not mounted.
func TestGrokPEPFallaCerradoConUnaConfigRota(t *testing.T) {
	writeGrokPEPConfig(t, `{"tenant": esto no es json`)
	if _, err := buildGrokHookPEPServer(&engine{}, sessions.New(), discardLog()); err == nil {
		t.Fatal("an unreadable configuration has to make startup fail, not be mounted halfway")
	}
}
