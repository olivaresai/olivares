// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !enterprise

package main

import (
	"crypto/ed25519"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/agenttoolsapi"
	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// The tool installer in a build without catalog refuses a declared tool, naming the edition
// that carries the catalog, and changes nothing.
func TestToolInstallRefusesUnadmittedDeclarationWithoutCatalog(t *testing.T) {
	ctx := t.Context()
	root := filepath.Join(t.TempDir(), "tools")
	st, err := coreengine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.System(ctx, func(sc store.SystemScope) error { _, err := sc.EnsureSystemTenant(ctx); return err }); err != nil {
		t.Fatal(err)
	}
	tools, err := agenttoolsapi.New(ctx, toolinstall.NewEngineWithCapabilities(nil, toolinstall.EngineOptions{}), root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer tools.Close()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := audit.NewSigner(priv)
	if err != nil {
		t.Fatal(err)
	}
	authenticator := auth.NewAuthenticator(st, nil)
	srv, err := api.New(api.Options{Store: st, Authenticator: authenticator, Authorizer: auth.NewAuthorizer(nil), PrincipalEvidenceProducer: authenticator, Signer: signer, SetupToken: secure.NewSetupToken(filepath.Join(t.TempDir(), "setup.token")), Modules: []api.Module{tools}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := authenticator.BootstrapSuperadmin(ctx, "fixture@example.invalid", "fixture-password-123"); err != nil {
		t.Fatal(err)
	}
	token, _, err := authenticator.Login(ctx, "fixture@example.invalid", "fixture-password-123", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}

	tenant := createOrganizationFixture(t, st, "Fixture", "fixture").TenantID
	server := httptest.NewServer(srv.Handler())
	defer server.Close()
	cli := func(words ...string) error {
		_, _, err := execSessionCLI(t, nil, append(words, "--server", server.URL, "--token", token, "--tenant", tenant.String())...)
		return err
	}
	assertRefused := func() {
		t.Helper()
		err := cli("tool", "install", "--from", "https://git.example/fixture.git", "--version", "1.0.0")
		if exitcode.From(err) != exitcode.Edition || !strings.Contains(err.Error(), "Olivares AI Business") {
			t.Fatalf("tool install: %v", err)
		}
		if _, err := os.Stat(root); !os.IsNotExist(err) {
			t.Fatalf("a refused install changed the destination: %v", err)
		}
	}
	assertRefused()
	if exportedTree() {
		if err := cli("catalog", "admit", model.NewID().String()); exitcode.From(err) != exitcode.Edition || !strings.Contains(err.Error(), "Business") {
			t.Fatalf("catalog admission: %v", err)
		}
		assertRefused()
	}
}
