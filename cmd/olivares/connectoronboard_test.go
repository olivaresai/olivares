// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

// newOnboardHarness uses real source and sealed-secret stores with a started runtime.
// Its prepare seam substitutes connectors so live apply needs no external service.
func newOnboardHarness(t *testing.T) (*sourceReconciler, *auth.SourceStore, *auth.SecretStore) {
	t.Helper()
	ctx := context.Background()
	rt := runtime.New(runtime.Options{Logger: quietLog()})
	st, err := coreengine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, rt.RegisterSchema)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.System(ctx, func(sys store.SystemScope) error { _, e := sys.EnsureSystemTenant(ctx); return e }); err != nil {
		t.Fatalf("ensure system tenant: %v", err)
	}
	if err := rt.Start(ctx); err != nil {
		t.Fatalf("start runtime: %v", err)
	}
	t.Cleanup(func() { _ = rt.Stop(context.Background()); _ = st.Close() })

	srcStore := auth.NewSourceStore(st)
	sealer, err := newSecretSealer(t.TempDir(), os.Getenv)
	if err != nil {
		t.Fatalf("secret sealer: %v", err)
	}
	secretStore := auth.NewSecretStore(st, sealer)
	resolver := newSecretResolver(secretStore, os.Getenv, quietLog())
	sr := newSourceReconciler(rt, srcStore, resolver, secretStore, t.TempDir(), nil, quietLog())
	sr.prepare = func(_ context.Context, def model.SourceDef) (*runtime.PreparedSource, sdk.Config, string) {
		return sr.rt.PrepareInProcSource(&recFakeSource{name: "olivares." + def.Kind}), sdk.Config{Settings: def.Config}, ""
	}
	return sr, srcStore, secretStore
}

// Every in-process kind offered by the API must construct through source routing.
func TestConnectorCatalogKindsBuild(t *testing.T) {
	infos, err := (&sourceReconciler{}).ListConnectors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range infos {
		if info.Transport != "in_process" {
			continue
		}
		if info.Class == "document" {
			if src, ok := buildContentSource(info.Kind, nil); !ok || src == nil {
				t.Errorf("catalog document kind %q does not build via content routing", info.Kind)
			}
			continue
		}
		if conn, ok := buildInProcSource(info.Kind); !ok || conn == nil {
			t.Errorf("catalog kind %q does not build via source routing", info.Kind)
		}
	}
}

// TestListConnectorsShapesCatalog proves the catalog carries real declared fields for
// an in-process kind and honestly degrades for an out-of-process (plugin) kind.
func TestListConnectorsShapesCatalog(t *testing.T) {
	sr, _, _ := newOnboardHarness(t)
	infos, err := sr.ListConnectors(context.Background())
	if err != nil {
		t.Fatalf("list connectors: %v", err)
	}
	byKind := map[string]api.ConnectorInfo{}
	for _, i := range infos {
		byKind[i.Kind] = i
	}

	// vault-audit is in-process: fields are known and at least one is a Secret field.
	v, ok := byKind["vault-audit"]
	if !ok {
		t.Fatal("catalog missing the in-process 'vault-audit' kind")
	}
	if v.Transport != "in_process" || !v.FieldsKnown {
		t.Fatalf("vault-audit info = %+v, want in_process + fields_known", v)
	}
	hasSecret := false
	for _, f := range v.Fields {
		if f.Secret {
			hasSecret = true
		}
	}
	if !hasSecret {
		t.Errorf("vault-audit should declare at least one Secret field; fields = %+v", v.Fields)
	}

	// claude is out-of-process: the host knows no fields (honest degradation).
	c, ok := byKind["claude"]
	if !ok {
		t.Fatal("catalog missing the out-of-process 'claude' kind")
	}
	if c.Transport != "plugin" || c.FieldsKnown || len(c.Fields) != 0 {
		t.Fatalf("claude info = %+v, want plugin + !fields_known + no fields", c)
	}
}

// TestPutConnectorSealsInlineSecret is the heart of this: an inline credential is
// sealed into the secret store and the durable roster keeps ONLY a reference.
func TestPutConnectorSealsInlineSecret(t *testing.T) {
	sr, srcStore, secretStore := newOnboardHarness(t)
	ctx := context.Background()

	res, err := sr.PutConnector(ctx, recAdmin(), api.ConnectorOnboardInput{
		Name: "vault-prod", Kind: "vault-audit", Tenant: "acme", Enabled: true,
		Config:  map[string]string{"base_url": "https://vault.example:8200"},
		Secrets: map[string]string{"token": "hvs.SUPERSECRETVALUE"},
	})
	if err != nil {
		t.Fatalf("put connector: %v", err)
	}
	if !res.Persisted {
		t.Fatalf("apply result = %+v, want persisted", res)
	}

	def, found, err := srcStore.Get(ctx, auth.GlobalSourceScope, "vault-prod")
	if err != nil || !found {
		t.Fatalf("get source = %v found=%v", err, found)
	}
	const wantRef = "store:source/vault-prod/token"
	if def.Config["token"] != wantRef {
		t.Fatalf("roster token = %q, want the sealed reference %q", def.Config["token"], wantRef)
	}
	if def.Config["base_url"] != "https://vault.example:8200" {
		t.Errorf("non-secret setting not preserved: %v", def.Config)
	}
	// The durable roster MUST NOT carry the literal credential anywhere.
	for k, v := range def.Config {
		if v == "hvs.SUPERSECRETVALUE" {
			t.Fatalf("roster leaked the literal credential in field %q", k)
		}
	}
	// The sealed value is in the secret store (a non-secret hint, the real value on Resolve).
	view, ok, err := secretStore.Get(ctx, auth.GlobalSecretScope, "source/vault-prod/token")
	if err != nil || !ok {
		t.Fatalf("owned secret get = %v ok=%v", err, ok)
	}
	if view.Hint == "" {
		t.Error("owned secret should carry a non-secret hint")
	}
	got, err := secretStore.Resolve(ctx, auth.GlobalSecretScope, "source/vault-prod/token")
	if err != nil || string(got) != "hvs.SUPERSECRETVALUE" {
		t.Fatalf("owned secret resolve = %q,%v, want the sealed value", string(got), err)
	}
}

func TestPutConnectorRotatesOwnedSecretWithoutChangingReference(t *testing.T) {
	requests := make(chan string, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Header.Get("X-Vault-Token")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"name":"fixture-entity"}}`))
	}))
	defer server.Close()
	// One attributable access, so every Gather resolves its entity with the configured token.
	auditLog := filepath.Join(t.TempDir(), "audit.jsonl")
	if err := os.WriteFile(auditLog, []byte(`{"type":"response","time":"2026-06-10T08:00:00Z","auth":{"entity_id":"ent-fixture"},"request":{"operation":"read","path":"secret/data/app","mount_class":"secret"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sr, sources, _ := newOnboardHarness(t)
	sr.prepare = sr.defaultPrepare
	ctx := context.Background()
	waitForCredential := func(want string) {
		t.Helper()
		deadline := time.NewTimer(2 * time.Second)
		defer deadline.Stop()
		for {
			select {
			case got := <-requests:
				if got == want {
					return
				}
			case <-deadline.C:
				t.Fatal("the running connector did not use the expected credential")
			}
		}
	}
	in := api.ConnectorOnboardInput{
		Name: "vault-rotation", Kind: "vault-audit", Tenant: "acme", Enabled: true, PollSeconds: 3600,
		Config:  map[string]string{"path": auditLog, "resolve_entities": "true", "base_url": server.URL},
		Secrets: map[string]string{"token": "fixture-initial"},
	}
	res, err := sr.PutConnector(ctx, recAdmin(), in)
	if err != nil || !res.Persisted || !res.Applied || res.Action != "added" {
		t.Fatalf("initial apply = %+v, err=%v", res, err)
	}
	waitForCredential("fixture-initial")
	before, found, err := sources.Get(ctx, auth.GlobalSourceScope, in.Name)
	if err != nil || !found {
		t.Fatalf("initial definition: found=%v err=%v", found, err)
	}
	in.Secrets["token"] = ""
	res, err = sr.PutConnector(ctx, recAdmin(), in)
	if err != nil || !res.Applied || res.Action != "unchanged" {
		t.Fatalf("blank-secret edit = %+v, err=%v", res, err)
	}
	in.Secrets["token"] = "fixture-replacement"
	res, err = sr.PutConnector(ctx, recAdmin(), in)
	if err != nil || !res.Persisted || !res.Applied || res.Action != "rotated" {
		t.Errorf("credential-only edit = %+v, err=%v", res, err)
	}
	waitForCredential("fixture-replacement")
	after, found, err := sources.Get(ctx, auth.GlobalSourceScope, in.Name)
	if err != nil || !found || before.ID != after.ID || !reflect.DeepEqual(before.Config, after.Config) {
		t.Fatalf("credential rotation changed source identity/config: found=%v err=%v", found, err)
	}
	if after.Config["token"] != "store:source/vault-rotation/token" {
		t.Fatal("the roster must retain only the owned credential reference")
	}
	sr.prepare = func(context.Context, model.SourceDef) (*runtime.PreparedSource, sdk.Config, string) {
		return nil, sdk.Config{}, "temporary preparation refusal"
	}
	in.Secrets["token"] = "fixture-retry"
	res, err = sr.PutConnector(ctx, recAdmin(), in)
	if err != nil || !res.Persisted || res.Applied || !sr.rt.SourceIsRegistered(in.Name) {
		t.Fatalf("refused rotation = %+v, err=%v", res, err)
	}
	sr.prepare = sr.defaultPrepare
	report, err := sr.ReloadSources(ctx, recAdmin())
	if err != nil || !reflect.DeepEqual(report.Rotated, []string{in.Name}) {
		t.Fatalf("retry after refusal = %+v, err=%v", report, err)
	}
	waitForCredential("fixture-retry")
}

// TestPutConnectorBlankKeepsAndReferencePassthrough covers the two non-sealing
// branches: a blank secret field keeps the stored reference, and a value that is
// already a reference is used verbatim (reuse an existing/external secret).
func TestPutConnectorBlankKeepsAndReferencePassthrough(t *testing.T) {
	sr, srcStore, _ := newOnboardHarness(t)
	ctx := context.Background()

	// 1) Seal an inline secret.
	if _, err := sr.PutConnector(ctx, recAdmin(), api.ConnectorOnboardInput{
		Name: "vault-prod", Kind: "vault-audit", Tenant: "acme", Enabled: true,
		Config:  map[string]string{"base_url": "https://a:8200"},
		Secrets: map[string]string{"token": "hvs.ORIGINAL"},
	}); err != nil {
		t.Fatalf("initial put: %v", err)
	}

	// 2) Edit with a BLANK secret (and a changed non-secret setting): the token
	// reference is preserved (blank = keep the stored sealed value).
	if _, err := sr.PutConnector(ctx, recAdmin(), api.ConnectorOnboardInput{
		Name: "vault-prod", Kind: "vault-audit", Tenant: "acme", Enabled: true,
		Config:  map[string]string{"base_url": "https://b:8200"},
		Secrets: map[string]string{"token": ""},
	}); err != nil {
		t.Fatalf("blank-keep put: %v", err)
	}
	def, _, _ := srcStore.Get(ctx, auth.GlobalSourceScope, "vault-prod")
	if def.Config["token"] != "store:source/vault-prod/token" {
		t.Fatalf("blank edit lost the token reference: %v", def.Config)
	}
	if def.Config["base_url"] != "https://b:8200" {
		t.Errorf("blank edit did not update the non-secret setting: %v", def.Config)
	}

	// 3) Point the field at an existing/external reference: stored verbatim, NOT sealed.
	if _, err := sr.PutConnector(ctx, recAdmin(), api.ConnectorOnboardInput{
		Name: "vault-prod", Kind: "vault-audit", Tenant: "acme", Enabled: true,
		Config:  map[string]string{"base_url": "https://b:8200"},
		Secrets: map[string]string{"token": "vault:secret/data/prod#token"},
	}); err != nil {
		t.Fatalf("reference put: %v", err)
	}
	def, _, _ = srcStore.Get(ctx, auth.GlobalSourceScope, "vault-prod")
	if def.Config["token"] != "vault:secret/data/prod#token" {
		t.Fatalf("reference field not stored verbatim: %v", def.Config)
	}
}

// TestDeleteConnectorCascadesOwnedSecretOnly proves a delete removes the
// onboarding-OWNED sealed credential but leaves an operator-supplied reference's
// target untouched.
func TestDeleteConnectorCascadesOwnedSecretOnly(t *testing.T) {
	sr, srcStore, secretStore := newOnboardHarness(t)
	ctx := context.Background()

	// A standalone, operator-managed secret the connector merely references.
	if _, err := secretStore.Put(ctx, recAdmin(), auth.GlobalSecretScope, "shared-cred", "shared-value", "operator-owned"); err != nil {
		t.Fatalf("seed shared secret: %v", err)
	}

	// A connector with an inline (owned) token AND a non-secret field referencing the
	// shared secret.
	if _, err := sr.PutConnector(ctx, recAdmin(), api.ConnectorOnboardInput{
		Name: "vault-a", Kind: "vault-audit", Tenant: "acme", Enabled: true,
		Config:  map[string]string{"base_url": "https://a:8200", "extra_ref": "store:shared-cred"},
		Secrets: map[string]string{"token": "hvs.OWNED"},
	}); err != nil {
		t.Fatalf("put connector: %v", err)
	}

	res, err := sr.DeleteConnector(ctx, recAdmin(), "vault-a")
	if err != nil {
		t.Fatalf("delete connector: %v", err)
	}
	if !res.Persisted || res.Action != "removed" {
		t.Fatalf("delete result = %+v", res)
	}
	if _, found, _ := srcStore.Get(ctx, auth.GlobalSourceScope, "vault-a"); found {
		t.Fatal("source still present after delete")
	}
	// The owned credential is gone.
	if _, ok, _ := secretStore.Get(ctx, auth.GlobalSecretScope, "source/vault-a/token"); ok {
		t.Error("onboarding-owned secret should be cascade-deleted")
	}
	// The operator-managed shared secret is untouched.
	if got, err := secretStore.Resolve(ctx, auth.GlobalSecretScope, "shared-cred"); err != nil || string(got) != "shared-value" {
		t.Errorf("operator-managed shared secret must survive: %q %v", string(got), err)
	}
}

// TestTestConnectorRejectsUnsupportedKinds proves the connectivity test is honest
// about what it cannot probe on the host.
func TestTestConnectorRejectsUnsupportedKinds(t *testing.T) {
	sr, _, _ := newOnboardHarness(t)
	ctx := context.Background()

	if err := sr.TestConnector(ctx, recAdmin(), api.ConnectorOnboardInput{Name: "x", Kind: "no-such-kind", Tenant: "acme"}); !errors.Is(err, auth.ErrBadSourceDef) {
		t.Errorf("unknown kind test = %v, want ErrBadSourceDef", err)
	}
	// A plugin (out-of-process) kind cannot be opened on the host; honest refusal.
	if err := sr.TestConnector(ctx, recAdmin(), api.ConnectorOnboardInput{Name: "x", Kind: "claude", Tenant: "acme"}); !errors.Is(err, auth.ErrBadSourceDef) {
		t.Errorf("plugin kind test = %v, want ErrBadSourceDef (validated on save)", err)
	}
}

// TestResolveTestConfig proves the test-config builder: a blank secret field opens
// the EXISTING sealed value via its stored reference, and an inline literal is
// overlaid AFTER resolution (so the resolver's strict mode never sees it).
func TestResolveTestConfig(t *testing.T) {
	sr, srcStore, secretStore := newOnboardHarness(t)
	ctx := context.Background()

	// An existing source whose token references a sealed secret = "STORED-SECRET".
	if _, err := secretStore.Put(ctx, recAdmin(), auth.GlobalSecretScope, "source/vp/token", "STORED-SECRET", ""); err != nil {
		t.Fatalf("seal: %v", err)
	}
	if _, err := srcStore.Put(ctx, recAdmin(), model.SourceDef{
		Scope: auth.GlobalSourceScope, Name: "vp", Kind: "vault", Tenant: "acme", Enabled: true,
		Config: map[string]string{"token": "store:source/vp/token"},
	}); err != nil {
		t.Fatalf("seed source: %v", err)
	}

	desc := sdk.Descriptor{ConfigFields: []sdk.ConfigField{{Key: "token", Secret: true}, {Key: "base_url"}}}

	// Blank token → opens the stored sealed value.
	resolved, err := sr.resolveTestConfig(ctx, desc, api.ConnectorOnboardInput{
		Name: "vp", Config: map[string]string{"base_url": "https://x"}, Secrets: map[string]string{"token": ""},
	})
	if err != nil {
		t.Fatalf("resolve (blank): %v", err)
	}
	if resolved.Settings["token"] != "STORED-SECRET" {
		t.Fatalf("blank token resolved to %q, want the opened stored value", resolved.Settings["token"])
	}

	// Inline literal → overlaid verbatim (the resolver never rejected it).
	resolved, err = sr.resolveTestConfig(ctx, desc, api.ConnectorOnboardInput{
		Name: "vp", Secrets: map[string]string{"token": "TYPED-NOW"},
	})
	if err != nil {
		t.Fatalf("resolve (literal): %v", err)
	}
	if resolved.Settings["token"] != "TYPED-NOW" {
		t.Fatalf("inline token resolved to %q, want the typed literal", resolved.Settings["token"])
	}
}

// switchCaseKinds parses a composition-root file and returns every case label
// (kind string) of the named builder function's switch. Reading the source is
// deliberate: Go cannot enumerate a switch at runtime, and a maintained shadow list
// would itself drift — the AST is the ground truth the catalogs must cover.
func switchCaseKinds(t *testing.T, filename, funcName string) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", filename, err)
	}
	var kinds []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != funcName {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			cc, ok := n.(*ast.CaseClause)
			if !ok {
				return true
			}
			for _, expr := range cc.List {
				lit, ok := expr.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				kind, uerr := strconv.Unquote(lit.Value)
				if uerr != nil {
					t.Fatalf("unquote case label %s: %v", lit.Value, uerr)
				}
				kinds = append(kinds, kind)
			}
			return true
		})
	}
	if len(kinds) == 0 {
		t.Fatalf("found no case kinds in %s (did the function move out of %s?)", funcName, filename)
	}
	return kinds
}

// Canonical source kinds are offered once; aliases still construct without cards.
func TestConnectorCatalogCoversSwitch(t *testing.T) {
	excluded := map[string]string{
		"pg-audit":      "pgaudit",
		"s3-cloudtrail": "s3cloudtrail",
	}
	for alias, canonical := range editionDirectoryAliasesTest() {
		excluded[alias] = canonical
	}
	infos, err := (&sourceReconciler{}).ListConnectors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	offered := map[string]bool{}
	for _, info := range infos {
		if info.Transport != "in_process" {
			continue
		}
		if offered[info.Kind] {
			t.Errorf("catalog offers kind %q more than once", info.Kind)
		}
		offered[info.Kind] = true
	}
	for kind := range inProcSourceFactories {
		if !offered[kind] {
			t.Errorf("source kind %q is not offered in the catalog", kind)
		}
	}
	for alias := range inProcSourceAliases {
		if _, ok := excluded[alias]; !ok {
			t.Errorf("source alias %q has no declared canonical catalog kind", alias)
		}
	}
	for alias, canonical := range excluded {
		conn, ok := buildInProcSource(alias)
		target, targetOK := buildInProcSource(canonical)
		if !ok || !targetOK || conn == nil || target == nil {
			t.Errorf("alias %q or canonical kind %q does not construct", alias, canonical)
			continue
		}
		if !reflect.DeepEqual(conn.Descriptor(), target.Descriptor()) {
			t.Errorf("alias %q differs from canonical kind %q", alias, canonical)
		}
		if conn == target {
			t.Errorf("alias %q and canonical kind %q share a source instance", alias, canonical)
		}
		if offered[alias] || !offered[canonical] {
			t.Errorf("alias %q must be offered only as canonical kind %q", alias, canonical)
		}
	}
}

// --- hosting, the self-hosted-vs-vendor answer an operator reads at a glance ---

// TestHostingFromFields drives the DERIVATION directly, including the two directions a
// "local is self-hosted" assertion alone cannot distinguish: a rule that answered
// self_hosted for everything would pass that assertion, and so would a rule that only
// ever looked at the FIRST field.
func TestHostingFromFields(t *testing.T) {
	f := func(key, def string) sdk.ConfigField {
		return sdk.ConfigField{Key: key, Type: sdk.FieldString, Default: def}
	}
	cases := []struct {
		name   string
		fields []sdk.ConfigField
		want   string
	}{
		{"loopback name", []sdk.ConfigField{f("u", "http://localhost:11434")}, api.HostingSelfHosted},
		{"loopback ipv4", []sdk.ConfigField{f("u", "https://127.0.0.1:8200")}, api.HostingSelfHosted},
		{"loopback ipv4 not dot one", []sdk.ConfigField{f("u", "http://127.9.9.9:8080")}, api.HostingSelfHosted},
		{"loopback ipv6", []sdk.ConfigField{f("u", "http://[::1]:8080")}, api.HostingSelfHosted},
		// The operator's OWN NETWORK is not a vendor cloud. Before the contrast these
		// four were classified vendor_hosted, which is the one answer nobody is at.
		{"rfc1918 ten", []sdk.ConfigField{f("u", "http://10.0.0.5:8080")}, api.HostingSelfHosted},
		{"rfc1918 192.168", []sdk.ConfigField{f("u", "https://192.168.1.10")}, api.HostingSelfHosted},
		{"link-local", []sdk.ConfigField{f("u", "http://169.254.169.254")}, api.HostingSelfHosted},
		{"cgnat / overlay", []sdk.ConfigField{f("u", "http://100.101.102.103:11434")}, api.HostingSelfHosted},
		{"ipv6 ULA", []sdk.ConfigField{f("u", "http://[fd00::1]:8200")}, api.HostingSelfHosted},
		{"unspecified", []sdk.ConfigField{f("u", "http://0.0.0.0:8080")}, api.HostingSelfHosted},
		// …and a PUBLIC address still is one: without this the rule could answer
		// self_hosted for every IP literal and the cases above would prove nothing.
		{"public ipv4 literal", []sdk.ConfigField{f("u", "https://8.8.8.8")}, api.HostingVendorHosted},
		{"public ipv6 literal", []sdk.ConfigField{f("u", "https://[2606:4700::1111]")}, api.HostingVendorHosted},
		{"vendor url", []sdk.ConfigField{f("u", "https://api.openai.com")}, api.HostingVendorHosted},
		// ORDER must not decide: vendor first, loopback second, still self-hosted.
		{"vendor then loopback", []sdk.ConfigField{
			f("a", "https://api.example.com"), f("b", "http://localhost:9000"),
		}, api.HostingSelfHosted},
		{"loopback then vendor", []sdk.ConfigField{
			f("a", "http://localhost:9000"), f("b", "https://api.example.com"),
		}, api.HostingSelfHosted},
		// The NON-FIRING direction: nothing that parses as an http(s) URL ⇒ unknown.
		{"no defaults at all", []sdk.ConfigField{{Key: "token", Type: sdk.FieldString, Secret: true}}, api.HostingUnknown},
		{"non-url default", []sdk.ConfigField{f("region", "eu-west-1")}, api.HostingUnknown},
		{"path default", []sdk.ConfigField{f("dir", "/etc/olivares")}, api.HostingUnknown},
		{"non-http scheme", []sdk.ConfigField{f("u", "postgres://localhost:5432/db")}, api.HostingUnknown},
		{"empty field list", nil, api.HostingUnknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := hostingFromFields(c.fields); got != c.want {
				t.Errorf("hostingFromFields = %q, want %q", got, c.want)
			}
		})
	}
}

// TestListConnectorsHostingIsDerivedFromTheRealCatalog pins the answer for the kinds an
// operator actually confuses, against the REAL descriptors this build composes — not a
// fixture. gemini / gemini-cli / vertex are THREE different things and are asserted as
// three, so a change that collapsed them would fail here.
func TestListConnectorsHostingIsDerivedFromTheRealCatalog(t *testing.T) {
	sr, _, _ := newOnboardHarness(t)
	infos, err := sr.ListConnectors(context.Background())
	if err != nil {
		t.Fatalf("list connectors: %v", err)
	}
	byKind := map[string]api.ConnectorInfo{}
	for _, i := range infos {
		byKind[i.Kind] = i
	}

	want := map[string]string{
		// The three base providers exists to make visible.
		"local":  api.HostingSelfHosted,
		"openai": api.HostingVendorHosted,
		"gemini": api.HostingVendorHosted,
		// The two kinds an operator mixes up with gemini. Distinct rows, distinct answers.
		"gemini-cli": api.HostingUnknown,      // a local settings.json observer: no endpoint
		"vertex":     api.HostingVendorHosted, // Google's cloud
		// The other measured loopback kind, so the rule cannot quietly narrow to `local`.
		"vault-audit": api.HostingSelfHosted,
	}
	selfHosted := []string{"local", "vault-audit"}
	// Business builds also offer the Vault roster connector, which defaults to loopback too.
	if _, ok := byKind["vault"]; ok {
		want["vault"] = api.HostingSelfHosted
		selfHosted = append(selfHosted, "vault")
	}
	for kind, wantHosting := range want {
		info, ok := byKind[kind]
		if !ok {
			t.Errorf("catalog missing kind %q", kind)
			continue
		}
		if info.Hosting != wantHosting {
			t.Errorf("kind %q hosting = %q, want %q", kind, info.Hosting, wantHosting)
		}
	}

	// Every kind carries one of the three answers — an empty string would render as a
	// missing badge that looks like "vendor" to a reader.
	for _, i := range infos {
		switch i.Hosting {
		case api.HostingSelfHosted, api.HostingVendorHosted, api.HostingUnknown:
		default:
			t.Errorf("kind %q has hosting %q, outside the vocabulary", i.Kind, i.Hosting)
		}
		// A plugin's fields are not host-known, so it can only honestly be unknown.
		if i.Transport == "plugin" && i.Hosting != api.HostingUnknown {
			t.Errorf("plugin kind %q claims hosting %q; the host cannot introspect it", i.Kind, i.Hosting)
		}
	}

	// The DISTRIBUTION, measured against the live catalog on 2026-08-09. This is what
	// makes the assertions above more than three lucky rows: a rule that answered
	// self_hosted (or vendor_hosted) too eagerly moves these counts even when local,
	// openai and gemini stay right.
	counts := map[string]int{}
	for _, i := range infos {
		counts[i.Hosting]++
	}
	if counts[api.HostingSelfHosted] != len(selfHosted) {
		t.Errorf("self_hosted count = %d, want %d %v. "+
			"A new loopback-defaulting connector is a REAL change: re-measure and update this number.",
			counts[api.HostingSelfHosted], len(selfHosted), selfHosted)
	}
	if counts[api.HostingVendorHosted] == 0 || counts[api.HostingUnknown] == 0 {
		t.Errorf("degenerate distribution self=%d vendor=%d unknown=%d: a classifier that answers "+
			"the same thing for every input has not classified anything",
			counts[api.HostingSelfHosted], counts[api.HostingVendorHosted], counts[api.HostingUnknown])
	}
}

// TestHostingKnownCounterexample records, as an executable statement, the ONE kind in
// this build whose hosting answer does not mean what the badge implies.
//
// `mcp` declares three auxiliary public feeds (registry, deprecation, Docker catalog),
// all opt-in, while the servers it actually introspects come from config and may be
// local stdio commands. The derivation reads declared default endpoints, so it says
// vendor_hosted. That is a real limitation, and this test exists so it stays VISIBLE:
// if a later change makes `mcp` unknown (or gives the SDK the semantic metadata that
// would fix it properly), this fails and the comment gets corrected with it, instead of
// the limitation quietly outliving its own documentation.
func TestHostingKnownCounterexample(t *testing.T) {
	sr, _, _ := newOnboardHarness(t)
	infos, err := sr.ListConnectors(context.Background())
	if err != nil {
		t.Fatalf("list connectors: %v", err)
	}
	for _, i := range infos {
		if i.Kind != "mcp" {
			continue
		}
		if i.Hosting != api.HostingVendorHosted {
			t.Fatalf("mcp hosting = %q, want %q. If this changed on purpose, update the "+
				"KNOWN COUNTEREXAMPLE note on hostingFromFields in the same commit.",
				i.Hosting, api.HostingVendorHosted)
		}
		return
	}
	t.Fatal("catalog no longer offers the 'mcp' kind; the counterexample note is stale")
}

// TestPutConnectorSealsPerSourceNotPerKind: onboarding two connectors of the SAME
// kind must give each its OWN sealed credential, under its OWN name, and wire both.
// The whole point of running several sources of one kind is that they can hold
// different credentials — a kind must never select a credential, and neither
// registration may end up referencing the other's secret.
func TestPutConnectorSealsPerSourceNotPerKind(t *testing.T) {
	sr, srcStore, secretStore := newOnboardHarness(t)
	ctx := context.Background()

	for _, c := range []struct{ name, url, token string }{
		{"vault-eu", "https://vault.eu.example:8200", "hvs.FIRST-FICTIONAL-VALUE"},
		{"vault-us", "https://vault.us.example:8200", "hvs.SECOND-FICTIONAL-VALUE"},
	} {
		res, err := sr.PutConnector(ctx, recAdmin(), api.ConnectorOnboardInput{
			Name: c.name, Kind: "vault-audit", Tenant: "acme", Enabled: true,
			Config:  map[string]string{"base_url": c.url},
			Secrets: map[string]string{"token": c.token},
		})
		if err != nil {
			t.Fatalf("onboard %s: %v", c.name, err)
		}
		if !res.Persisted || !res.Applied {
			t.Fatalf("onboard %s = %+v, want persisted and applied (a second connector of one kind is a second source)", c.name, res)
		}
	}

	// Two rows, two references, two sealed secrets — none of them shared.
	for name, want := range map[string]struct{ ref, value, url string }{
		"vault-eu": {"store:source/vault-eu/token", "hvs.FIRST-FICTIONAL-VALUE", "https://vault.eu.example:8200"},
		"vault-us": {"store:source/vault-us/token", "hvs.SECOND-FICTIONAL-VALUE", "https://vault.us.example:8200"},
	} {
		def, found, err := srcStore.Get(ctx, auth.GlobalSourceScope, name)
		if err != nil || !found {
			t.Fatalf("get %s = %v found=%v", name, err, found)
		}
		if def.Config["token"] != want.ref {
			t.Errorf("%s references %q, want its own %q", name, def.Config["token"], want.ref)
		}
		if def.Config["base_url"] != want.url {
			t.Errorf("%s base_url = %q, want its own %q", name, def.Config["base_url"], want.url)
		}
		got, rerr := secretStore.Resolve(ctx, auth.GlobalSecretScope, "source/"+name+"/token")
		if rerr != nil || string(got) != want.value {
			t.Errorf("%s owned secret resolve = %q,%v, want its own sealed value", name, string(got), rerr)
		}
	}

	// And both are wired, under their own names.
	live := liveNames(sr.rt)
	if live["vault-eu"] != runtime.StatusRunning || live["vault-us"] != runtime.StatusRunning {
		t.Fatalf("both onboarded connectors of one kind must run: %v", live)
	}
}
