// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func openKeyedFingerprintTestStore(t *testing.T) (store.Store, model.TenantID) {
	t.Helper()
	ctx := context.Background()
	st, err := coreengine.Open(ctx, store.Config{
		Engine: store.EngineSQLite,
		DSN:    filepath.Join(t.TempDir(), "secrets.db"),
	}, nil)
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var tenant model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		org, err := sys.CreateOrg(ctx, model.Org{Name: "contabilidad", Slug: "contabilidad", Status: model.StatusActive})
		tenant = org.TenantID
		return err
	}); err != nil {
		t.Fatalf("provision test org: %v", err)
	}
	return st, tenant
}

func testSecretStoreKeyedFingerprintAcrossServersBackupAndKeyRotation(t *testing.T) {
	clearSealerKeyEnv(t)
	ctx := context.Background()
	noEnv := func(string) string { return "" }
	actor := mustTestOperator("fingerprint-test")

	const (
		entryName   = "env/FACTURAS_API_KEY"
		firstSample = "alpha-sample-one"
		nextSample  = "beta-sample-two"
	)
	unsalted := func(v string) string {
		sum := sha256.Sum256([]byte(v))
		return hex.EncodeToString(sum[:])[:12]
	}

	// (a) Different server keys produce different fingerprints for the same secret.
	dirS1 := t.TempDir()
	dirS2 := t.TempDir()
	sealerS1, err := newSecretSealer(dirS1, noEnv)
	if err != nil {
		t.Fatalf("newSecretSealer S1: %v", err)
	}
	sealerS2, err := newSecretSealer(dirS2, noEnv)
	if err != nil {
		t.Fatalf("newSecretSealer S2: %v", err)
	}

	stS1, tenantS1 := openKeyedFingerprintTestStore(t)
	stS2, _ := openKeyedFingerprintTestStore(t)
	storeS1 := auth.NewSecretStore(stS1, sealerS1)
	storeS2 := auth.NewSecretStore(stS2, sealerS2)

	v1, err := storeS1.Put(ctx, actor, auth.GlobalSecretScope, entryName, firstSample, "Facturas token")
	if err != nil {
		t.Fatalf("Put S1: %v", err)
	}
	v2, err := storeS2.Put(ctx, actor, auth.GlobalSecretScope, entryName, firstSample, "Facturas token")
	if err != nil {
		t.Fatalf("Put S2: %v", err)
	}
	if v1.Hint == unsalted(firstSample) || v2.Hint == unsalted(firstSample) {
		t.Fatalf("hint equals unsalted SHA-256 prefix (%q): S1=%q S2=%q", unsalted(firstSample), v1.Hint, v2.Hint)
	}
	if v1.Hint == v2.Hint {
		t.Fatalf("two servers with distinct store keys produced the same fingerprint %q", v1.Hint)
	}
	if strings.Contains(v1.Hint, firstSample) || strings.Contains(v2.Hint, firstSample) {
		t.Fatalf("fingerprint leaked secret value: S1=%q S2=%q", v1.Hint, v2.Hint)
	}

	// (b) Same server key (including after restart or backup/restore carrying secret-store.key)
	// reproduces the identical fingerprint deterministically.
	dirRestored := t.TempDir()
	keyBytes, err := os.ReadFile(filepath.Join(dirS1, secretStoreKeyFile))
	if err != nil {
		t.Fatalf("read S1 key file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dirRestored, secretStoreKeyFile), keyBytes, 0o600); err != nil {
		t.Fatalf("copy S1 key file to restored dir: %v", err)
	}
	sealerRestored, err := newSecretSealer(dirRestored, noEnv)
	if err != nil {
		t.Fatalf("newSecretSealer restored: %v", err)
	}
	stRestored, _ := openKeyedFingerprintTestStore(t)
	storeRestored := auth.NewSecretStore(stRestored, sealerRestored)
	vRestored, err := storeRestored.Put(ctx, actor, auth.GlobalSecretScope, entryName, firstSample, "Facturas token")
	if err != nil {
		t.Fatalf("Put restored: %v", err)
	}
	if vRestored.Hint != v1.Hint {
		t.Fatalf("same server key produced %q after restore, want %q", vRestored.Hint, v1.Hint)
	}

	// (c) Secret rotation changes the fingerprint cleanly, while vault item kinds remain intact.
	vaultName := "vault/" + model.NewID().String() + "/portal"
	vVault, err := storeS1.PutVault(ctx, actor, tenantS1, vaultName, auth.VaultItem{
		Type: auth.VaultLogin, Username: "ana", Password: firstSample,
	}, "Personal login")
	if err != nil {
		t.Fatalf("PutVault: %v", err)
	}
	if vVault.Hint != "login" {
		t.Fatalf("vault item hint = %q, want \"login\"", vVault.Hint)
	}

	vRotated, err := storeS1.Put(ctx, actor, auth.GlobalSecretScope, entryName, nextSample, "Facturas token")
	if err != nil {
		t.Fatalf("Put rotate: %v", err)
	}
	if vRotated.Hint == v1.Hint || vRotated.Hint == unsalted(nextSample) {
		t.Fatalf("rotated secret hint = %q, want distinct keyed fingerprint (before=%q, unsalted=%q)", vRotated.Hint, v1.Hint, unsalted(nextSample))
	}

	// (d) Store root key rotation (RekeySecretStore) re-keys secret fingerprints to the
	// new store key inside the rekey transaction while preserving vault item kind hints.
	if _, err := auth.RekeySecretStore(ctx, stS1, sealerS1, sealerS2, actor, nil); err != nil {
		t.Fatalf("RekeySecretStore S1 -> S2: %v", err)
	}
	storeS1UnderKey2 := auth.NewSecretStore(stS1, sealerS2)
	afterRekey, ok, err := storeS1UnderKey2.Get(ctx, auth.GlobalSecretScope, entryName)
	if err != nil || !ok {
		t.Fatalf("Get after rekey = (%+v, %v, %v)", afterRekey, ok, err)
	}
	wantUnderKey2, err := storeS2.Put(ctx, actor, auth.GlobalSecretScope, entryName, nextSample, "Facturas token")
	if err != nil {
		t.Fatalf("Put reference on S2: %v", err)
	}
	if afterRekey.Hint != wantUnderKey2.Hint || afterRekey.Hint == vRotated.Hint {
		t.Fatalf("hint after store key rotation = %q, want %q (old key hint was %q)", afterRekey.Hint, wantUnderKey2.Hint, vRotated.Hint)
	}
	vaultAfterRekey, ok, err := storeS1UnderKey2.Get(ctx, tenantS1, vaultName)
	if err != nil || !ok || vaultAfterRekey.Hint != "login" {
		t.Fatalf("vault item after rekey = (%+v, %v, %v), want hint \"login\"", vaultAfterRekey, ok, err)
	}

	// Federation sealer keys also key SSO display hints per server.
	fedSealer1, err := newFederationSealer(dirS1, noEnv)
	if err != nil {
		t.Fatalf("newFederationSealer S1: %v", err)
	}
	fedSealer2, err := newFederationSealer(dirS2, noEnv)
	if err != nil {
		t.Fatalf("newFederationSealer S2: %v", err)
	}
	stFed1, _ := openKeyedFingerprintTestStore(t)
	stFed2, _ := openKeyedFingerprintTestStore(t)
	fed1 := auth.NewFederationService(stFed1, fedSealer1, newFederationBuilder(), auth.NoFederation{}, nil)
	fed2 := auth.NewFederationService(stFed2, fedSealer2, newFederationBuilder(), auth.NoFederation{}, nil)
	ssoIn := auth.FederationConfigInput{
		Protocol:         auth.ProtocolOIDC,
		Enabled:          false,
		OIDCIssuer:       "https://sso.contabilidad.example",
		OIDCClientID:     "olivares-web",
		OIDCClientSecret: firstSample,
	}
	fc1, err := fed1.PutConfig(ctx, actor, auth.GlobalFederationScope, ssoIn)
	if err != nil {
		t.Fatalf("PutConfig fed1: %v", err)
	}
	fc2, err := fed2.PutConfig(ctx, actor, auth.GlobalFederationScope, ssoIn)
	if err != nil {
		t.Fatalf("PutConfig fed2: %v", err)
	}
	if fc1.OIDCClientSecretHint == fc2.OIDCClientSecretHint || fc1.OIDCClientSecretHint == unsalted(firstSample) {
		t.Fatalf("SSO client secret hints were not server-keyed: S1=%q S2=%q unsalted=%q", fc1.OIDCClientSecretHint, fc2.OIDCClientSecretHint, unsalted(firstSample))
	}

	t.Run("upgrade_boot_reconciles_legacy_unsalted_hints", testUpgradeBootReconcilesLegacyUnsaltedHints)
	t.Run("production_sealers_implement_secret_fingerprinter", testProductionSealersImplementSecretFingerprinter)
}

func testProductionSealersImplementSecretFingerprinter(t *testing.T) {
	// Every production auth sealer (SecretSealer, FederationSealer, TOTPSeedSealer)
	// in cmd/olivares must implement auth.SecretFingerprinter so fingerprints remain
	// deterministic across restarts rather than falling back to ephemeral test keys.
	dir := t.TempDir()
	noEnv := func(string) string { return "" }
	s1, err := newSecretSealer(dir, noEnv)
	if err != nil {
		t.Fatalf("newSecretSealer: %v", err)
	}
	if _, ok := s1.(auth.SecretFingerprinter); !ok {
		t.Fatalf("%T does not implement auth.SecretFingerprinter", s1)
	}
	s2, err := newFederationSealer(dir, noEnv)
	if err != nil {
		t.Fatalf("newFederationSealer: %v", err)
	}
	if _, ok := s2.(auth.SecretFingerprinter); !ok {
		t.Fatalf("%T does not implement auth.SecretFingerprinter", s2)
	}
	s3, err := newTOTPSeedSealer(dir, noEnv)
	if err != nil {
		t.Fatalf("newTOTPSeedSealer: %v", err)
	}
	if _, ok := s3.(auth.SecretFingerprinter); !ok {
		t.Fatalf("%T does not implement auth.SecretFingerprinter", s3)
	}

	// AST census over non-test cmd/olivares/*.go files: any struct type returned by a
	// function whose return signature is auth.SecretSealer, auth.FederationSealer or
	// auth.TOTPSeedSealer must declare a Fingerprint method. Such a function may leave the
	// building to a function of this package (totpSealerFromKey); the struct type is then the
	// one that function returns a pointer to.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read cmd/olivares: %v", err)
	}
	fset := token.NewFileSet()
	sealerTypes := map[string]string{}
	fingerprintMethods := map[string]bool{}
	pointerResults := map[string]string{} // function of this package -> the type it returns a pointer to
	builders := map[string]string{}       // function whose answer a sealer's constructor returns -> its file
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, perr := parser.ParseFile(fset, name, nil, 0)
		if perr != nil {
			t.Fatalf("parse %s: %v", name, perr)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if fn.Recv != nil && len(fn.Recv.List) == 1 && fn.Name.Name == "Fingerprint" {
				recv := fn.Recv.List[0].Type
				if star, ok := recv.(*ast.StarExpr); ok {
					recv = star.X
				}
				if id, ok := recv.(*ast.Ident); ok {
					fingerprintMethods[id.Name] = true
				}
			}
			if fn.Type.Results == nil || fn.Body == nil {
				continue
			}
			if fn.Recv == nil && len(fn.Type.Results.List) > 0 {
				if star, ok := fn.Type.Results.List[0].Type.(*ast.StarExpr); ok {
					if id, ok := star.X.(*ast.Ident); ok {
						pointerResults[fn.Name.Name] = id.Name
					}
				}
			}
			returnsAuthSealer := false
			for _, res := range fn.Type.Results.List {
				sel, ok := res.Type.(*ast.SelectorExpr)
				if !ok {
					continue
				}
				pkg, ok := sel.X.(*ast.Ident)
				if ok && pkg.Name == "auth" && (sel.Sel.Name == "SecretSealer" || sel.Sel.Name == "FederationSealer" || sel.Sel.Name == "TOTPSeedSealer") {
					returnsAuthSealer = true
				}
			}
			if !returnsAuthSealer {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				ret, ok := n.(*ast.ReturnStmt)
				if !ok || len(ret.Results) == 0 {
					return true
				}
				if call, ok := ret.Results[0].(*ast.CallExpr); ok {
					if id, ok := call.Fun.(*ast.Ident); ok {
						builders[id.Name] = name
					}
					return true
				}
				unary, ok := ret.Results[0].(*ast.UnaryExpr)
				if !ok || unary.Op != token.AND {
					return true
				}
				comp, ok := unary.X.(*ast.CompositeLit)
				if !ok {
					return true
				}
				if id, ok := comp.Type.(*ast.Ident); ok {
					sealerTypes[id.Name] = name
				}
				return true
			})
		}
	}
	for fn, file := range builders {
		if typ, ok := pointerResults[fn]; ok {
			sealerTypes[typ] = file
		}
	}
	if len(sealerTypes) < 3 {
		t.Fatalf("expected at least 3 production auth sealer types in cmd/olivares, found %v", sealerTypes)
	}
	for typ, file := range sealerTypes {
		if !fingerprintMethods[typ] {
			t.Fatalf("production sealer type %s (%s) does not implement Fingerprint (auth.SecretFingerprinter)", typ, file)
		}
	}
}

func testUpgradeBootReconcilesLegacyUnsaltedHints(t *testing.T) {
	clearSealerKeyEnv(t)
	ctx := context.Background()
	noEnv := func(string) string { return "" }
	actor := mustTestOperator("fingerprint-upgrade-test")

	unsalted := func(v string) string {
		sum := sha256.Sum256([]byte(v))
		return hex.EncodeToString(sum[:])[:12]
	}

	const (
		entryName       = "env/FACTURAS_API_KEY"
		unopenableName  = "env/LEGACY_UNOPENABLE"
		secretSample    = "alpha-sample-one"
		oidcSample      = "beta-sample-two"
		samlKeySample   = "gamma-sample-three"
		samlSignSample  = "delta-sample-four"
		unopenableValue = "epsilon-sample-five"
		oidcIssuer      = "https://sso.contabilidad.example"
		oidcClientID    = "olivares-web"
		samlEntityID    = "https://sp.contabilidad.example"
		samlSSOURL      = "https://idp.contabilidad.example/sso"
	)

	dir := t.TempDir()
	resetBootProcessScope(t)
	eng1, err := boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", Logger: discardLog(), NoIngest: true})
	if err != nil {
		t.Fatalf("initial boot: %v", err)
	}

	var orgTenant model.TenantID
	if err := eng1.store.System(ctx, func(sys store.SystemScope) error {
		org, cerr := sys.CreateOrg(ctx, model.Org{Name: "contabilidad", Slug: "contabilidad", Status: model.StatusActive})
		orgTenant = org.TenantID
		return cerr
	}); err != nil {
		_ = eng1.Close()
		t.Fatalf("create org: %v", err)
	}

	vSecret, err := eng1.secretStore.Put(ctx, actor, auth.GlobalSecretScope, entryName, secretSample, "Facturas token")
	if err != nil {
		_ = eng1.Close()
		t.Fatalf("Put secret: %v", err)
	}
	wantSecretHint := vSecret.Hint

	vaultName := "vault/" + model.NewID().String() + "/portal"
	vVault, err := eng1.secretStore.PutVault(ctx, actor, orgTenant, vaultName, auth.VaultItem{
		Type: auth.VaultLogin, Username: "ana", Password: secretSample,
	}, "Portal login")
	if err != nil || vVault.Hint != "login" {
		_ = eng1.Close()
		t.Fatalf("PutVault = (%+v, %v), want hint \"login\"", vVault, err)
	}

	fedSealer, err := newFederationSealer(dir, noEnv)
	if err != nil {
		_ = eng1.Close()
		t.Fatalf("newFederationSealer: %v", err)
	}
	fedFP := fedSealer.(auth.SecretFingerprinter)
	oidcSealed, err := fedSealer.Seal(ctx, auth.GlobalFederationScope, []byte(oidcSample))
	if err != nil {
		_ = eng1.Close()
		t.Fatalf("seal OIDC secret: %v", err)
	}
	samlKeySealed, err := fedSealer.Seal(ctx, auth.GlobalFederationScope, []byte(samlKeySample))
	if err != nil {
		_ = eng1.Close()
		t.Fatalf("seal SAML SP key: %v", err)
	}
	samlSignSealed, err := fedSealer.Seal(ctx, auth.GlobalFederationScope, []byte(samlSignSample))
	if err != nil {
		_ = eng1.Close()
		t.Fatalf("seal SAML SP sign key: %v", err)
	}
	wantOIDCHint := fedFP.Fingerprint(auth.GlobalFederationScope, "oidc.client_secret|"+oidcIssuer+"|"+oidcClientID, []byte(oidcSample))
	wantSAMLKeyHint := fedFP.Fingerprint(auth.GlobalFederationScope, "saml.sp_key|"+samlEntityID+"|"+samlSSOURL, []byte(samlKeySample))
	wantSAMLSignHint := fedFP.Fingerprint(auth.GlobalFederationScope, "saml.sp_sign_key|"+samlEntityID+"|"+samlSSOURL, []byte(samlSignSample))

	totpSealer, err := newTOTPSeedSealer(dir, noEnv)
	if err != nil {
		_ = eng1.Close()
		t.Fatalf("newTOTPSeedSealer: %v", err)
	}
	totpFP := totpSealer.(auth.SecretFingerprinter)
	rawSeed := []byte("abcdefghijklmnopqrst")
	seedB32 := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(rawSeed)
	totpSealed, err := totpSealer.Seal(ctx, model.SystemTenantID, rawSeed)
	if err != nil {
		_ = eng1.Close()
		t.Fatalf("seal TOTP seed: %v", err)
	}

	var (
		fedCfgID model.ID
		userID   model.ID
		totpID   model.ID
	)
	if err := eng1.store.AuthMutate(ctx, func(as store.AuthScope) error {
		// Simulate pre-upgrade rows whose stored display hints are unsalted sha256(value)[:12].
		rows, _, lerr := as.Secrets().List(ctx, model.Query{Limit: 100})
		if lerr != nil {
			return lerr
		}
		for _, r := range rows {
			if r.Scope == auth.GlobalSecretScope && r.Name == entryName {
				r.Hint = unsalted(secretSample)
				if _, uerr := as.Secrets().Update(ctx, r); uerr != nil {
					return uerr
				}
			}
		}
		if _, cerr := as.Secrets().Create(ctx, model.SecretEntry{
			Scope:       auth.GlobalSecretScope,
			Name:        unopenableName,
			ValueSealed: "v1:corrupt",
			Hint:        unsalted(unopenableValue),
			Description: "Legacy unopenable entry",
		}); cerr != nil {
			return cerr
		}
		fc, cerr := as.FederationConfigs().Create(ctx, model.FederationConfig{
			TargetTenantID:         auth.GlobalFederationScope,
			Alias:                  model.DefaultFederationAlias,
			Protocol:               auth.ProtocolOIDC,
			Status:                 model.StatusInactive,
			OIDCIssuer:             oidcIssuer,
			OIDCClientID:           oidcClientID,
			OIDCClientSecretSealed: oidcSealed,
			OIDCClientSecretHint:   unsalted(oidcSample),
			SAMLEntityID:           samlEntityID,
			SAMLIDPSSOURL:          samlSSOURL,
			SAMLSPKeySealed:        samlKeySealed,
			SAMLSPKeyHint:          unsalted(samlKeySample),
			SAMLSPSignKeySealed:    samlSignSealed,
			SAMLSPSignKeyHint:      unsalted(samlSignSample),
		})
		if cerr != nil {
			return cerr
		}
		fedCfgID = fc.ID

		u, cerr := as.Users().Create(ctx, model.User{
			Email:       "lucia@contabilidad.example",
			DisplayName: "Lucia",
			Status:      model.StatusActive,
		})
		if cerr != nil {
			return cerr
		}
		userID = u.ID
		activated := model.NewTimestamp(time.Now().UTC())
		tc, cerr := as.TOTPCredentials().Create(ctx, model.TOTPCredential{
			AccountID:   userID,
			SeedSealed:  totpSealed,
			SeedHint:    unsalted(seedB32),
			Algorithm:   auth.TOTPDefaultAlgorithm,
			Digits:      auth.TOTPDefaultDigits,
			Period:      auth.TOTPDefaultPeriod,
			ConfirmedAt: &activated,
		})
		if cerr != nil {
			return cerr
		}
		totpID = tc.ID
		return nil
	}); err != nil {
		_ = eng1.Close()
		t.Fatalf("seed pre-upgrade unsalted hints: %v", err)
	}
	if err := eng1.Close(); err != nil {
		t.Fatalf("close eng1: %v", err)
	}
	wantTOTPHint := totpFP.Fingerprint(model.SystemTenantID, "totp.seed:"+userID.String(), []byte(seedB32))

	// First post-upgrade boot must reconcile every pre-existing unsalted hex hint to the
	// server-keyed HMAC fingerprint (or clear unopenable legacy hints) while preserving
	// vault item kind labels ("login").
	resetBootProcessScope(t)
	eng2, err := boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", Logger: discardLog(), NoIngest: true})
	if err != nil {
		t.Fatalf("upgrade boot: %v", err)
	}

	gotSecret, ok, err := eng2.secretStore.Get(ctx, auth.GlobalSecretScope, entryName)
	if err != nil || !ok {
		_ = eng2.Close()
		t.Fatalf("Get secret after upgrade boot = (%+v, %v, %v)", gotSecret, ok, err)
	}
	if gotSecret.Hint != wantSecretHint || gotSecret.Hint == unsalted(secretSample) {
		_ = eng2.Close()
		t.Fatalf("upgrade boot kept legacy secret hint %q, want server-keyed %q (unsalted=%q)", gotSecret.Hint, wantSecretHint, unsalted(secretSample))
	}

	gotUnopenable, ok, err := eng2.secretStore.Get(ctx, auth.GlobalSecretScope, unopenableName)
	if err != nil || !ok {
		_ = eng2.Close()
		t.Fatalf("Get unopenable secret after upgrade boot = (%+v, %v, %v)", gotUnopenable, ok, err)
	}
	if gotUnopenable.Hint != "" {
		_ = eng2.Close()
		t.Fatalf("upgrade boot left unopenable legacy hint %q, want empty", gotUnopenable.Hint)
	}

	gotVault, ok, err := eng2.secretStore.Get(ctx, orgTenant, vaultName)
	if err != nil || !ok || gotVault.Hint != "login" {
		_ = eng2.Close()
		t.Fatalf("vault item after upgrade boot = (%+v, %v, %v), want hint \"login\"", gotVault, ok, err)
	}

	var (
		secretVerAfterBoot2 int64
		fedAfterBoot2       model.FederationConfig
		totpAfterBoot2      model.TOTPCredential
	)
	if err := eng2.store.AuthView(ctx, func(as store.AuthScope) error {
		rows, _, lerr := as.Secrets().List(ctx, model.Query{Limit: 100})
		if lerr != nil {
			return lerr
		}
		for _, r := range rows {
			if r.Scope == auth.GlobalSecretScope && r.Name == entryName {
				secretVerAfterBoot2 = r.Version
			}
		}
		var gerr error
		fedAfterBoot2, gerr = as.FederationConfigs().Get(ctx, fedCfgID)
		if gerr != nil {
			return gerr
		}
		totpAfterBoot2, gerr = as.TOTPCredentials().Get(ctx, totpID)
		return gerr
	}); err != nil {
		_ = eng2.Close()
		t.Fatalf("AuthView after upgrade boot: %v", err)
	}
	if fedAfterBoot2.OIDCClientSecretHint != wantOIDCHint {
		_ = eng2.Close()
		t.Fatalf("OIDC hint after upgrade boot = %q, want %q", fedAfterBoot2.OIDCClientSecretHint, wantOIDCHint)
	}
	if fedAfterBoot2.SAMLSPKeyHint != wantSAMLKeyHint {
		_ = eng2.Close()
		t.Fatalf("SAML SP key hint after upgrade boot = %q, want %q", fedAfterBoot2.SAMLSPKeyHint, wantSAMLKeyHint)
	}
	if fedAfterBoot2.SAMLSPSignKeyHint != wantSAMLSignHint {
		_ = eng2.Close()
		t.Fatalf("SAML SP sign key hint after upgrade boot = %q, want %q", fedAfterBoot2.SAMLSPSignKeyHint, wantSAMLSignHint)
	}
	totpStatus, err := eng2.authr.TOTPStatusOf(ctx, userID)
	if err != nil {
		_ = eng2.Close()
		t.Fatalf("TOTPStatusOf after upgrade boot: %v", err)
	}
	if totpStatus.SeedHint != wantTOTPHint || totpAfterBoot2.SeedHint != wantTOTPHint {
		_ = eng2.Close()
		t.Fatalf("TOTP seed hint after upgrade boot = %q (db=%q), want %q", totpStatus.SeedHint, totpAfterBoot2.SeedHint, wantTOTPHint)
	}
	if err := eng2.Close(); err != nil {
		t.Fatalf("close eng2: %v", err)
	}

	// Subsequent restarts must keep every reconciled hint identical and perform zero writes.
	resetBootProcessScope(t)
	eng3, err := boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", Logger: discardLog(), NoIngest: true})
	if err != nil {
		t.Fatalf("second restart boot: %v", err)
	}
	defer func() { _ = eng3.Close() }()

	if err := eng3.store.AuthView(ctx, func(as store.AuthScope) error {
		rows, _, lerr := as.Secrets().List(ctx, model.Query{Limit: 100})
		if lerr != nil {
			return lerr
		}
		for _, r := range rows {
			if r.Scope == auth.GlobalSecretScope && r.Name == entryName {
				if r.Hint != wantSecretHint || r.Version != secretVerAfterBoot2 {
					t.Fatalf("second boot changed secret row: hint=%q ver=%d, want hint=%q ver=%d", r.Hint, r.Version, wantSecretHint, secretVerAfterBoot2)
				}
			}
		}
		fc, gerr := as.FederationConfigs().Get(ctx, fedCfgID)
		if gerr != nil {
			return gerr
		}
		if fc.OIDCClientSecretHint != wantOIDCHint || fc.SAMLSPKeyHint != wantSAMLKeyHint || fc.SAMLSPSignKeyHint != wantSAMLSignHint || fc.Version != fedAfterBoot2.Version {
			t.Fatalf("second boot changed federation config: %+v (ver %d), want ver %d", fc, fc.Version, fedAfterBoot2.Version)
		}
		tc, gerr := as.TOTPCredentials().Get(ctx, totpID)
		if gerr != nil {
			return gerr
		}
		if tc.SeedHint != wantTOTPHint || tc.Version != totpAfterBoot2.Version {
			t.Fatalf("second boot changed TOTP credential: hint=%q ver=%d, want hint=%q ver=%d", tc.SeedHint, tc.Version, wantTOTPHint, totpAfterBoot2.Version)
		}
		return nil
	}); err != nil {
		t.Fatalf("AuthView after second boot: %v", err)
	}
}
