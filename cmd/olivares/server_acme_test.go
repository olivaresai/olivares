// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-acme/lego/v4/challenge"
	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// fakeIssuer stands for the ACME authority: it records what it was asked and whether the
// provider it was given was built from the stored token.
type fakeIssuer struct {
	issued, renewed int
	due             bool
	fail            error
	provider        challenge.Provider
}

func (f *fakeIssuer) IssueInto(context.Context, string, string, string, time.Time) error {
	if f.fail != nil {
		return f.fail
	}
	f.issued++
	return nil
}

func (f *fakeIssuer) RenewInto(context.Context, string, string, string, time.Time) (bool, error) {
	if f.fail != nil {
		return false, f.fail
	}
	if !f.due {
		return false, nil
	}
	f.renewed++
	return true, nil
}

func acmeEngine(t *testing.T) (*serverACME, *fakeIssuer, *auth.SecretStore, store.Store, *int) {
	t.Helper()
	ctx := context.Background()
	rt := runtime.New(runtime.Options{Logger: quietLog()})
	st, err := coreengine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, rt.RegisterSchema)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.System(ctx, func(sys store.SystemScope) error { _, e := sys.EnsureSystemTenant(ctx); return e }); err != nil {
		t.Fatal(err)
	}
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Stop(context.Background()); _ = st.Close() })
	sealer, err := newSecretSealer(t.TempDir(), os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	secrets := auth.NewSecretStore(st, sealer)
	dir := t.TempDir()
	loads := 0
	a := newServerACME(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"), func() string { return "ai.corp.example" }, secrets,
		func() error { loads++; return nil }, st, quietLog())
	fake := &fakeIssuer{}
	a.issuer = func(_ secure.ACMESettings, dns challenge.Provider, _ string) acmeIssuer {
		fake.provider = dns
		return fake
	}
	return a, fake, secrets, st, &loads
}

// The engine keeps the DNS provider's token in the sealed store under a name only it writes, the
// settings beside the TLS files (0600, no token), and obtains a certificate as soon as they are
// saved; the daily pass renews only when due; removing forgets both. What it reports never holds
// the token, and an issuance is on the system ledger.
func TestServerACMEKeepsTheTokenSealedAndObtainsWhenSaved(t *testing.T) {
	ctx := context.Background()
	a, fake, secrets, st, loads := acmeEngine(t)
	admin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), Superadmin: true}
	const token = "dns-provider-token-0123456789"
	settings := secure.ACMESettings{Email: "it@corp.example", Provider: "cloudflare"}

	if err := a.save(ctx, admin, settings, ""); !errors.Is(err, api.ErrACMETokenRequired) {
		t.Fatalf("save with no token and none stored = %v, want ErrACMETokenRequired", err)
	}
	if err := a.save(ctx, admin, settings, token); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(a.settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), token) {
		t.Fatal("the settings file holds the token")
	}
	if info, _ := os.Stat(a.settingsPath); info.Mode().Perm() != 0o600 {
		t.Errorf("the settings file is %v, want 0600", info.Mode().Perm())
	}
	record := activeACMERecord(t, a)
	op, err := a.operator()
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := secrets.ResolveACMEDNSCredential(ctx, op, record)
	var stored sealedACMEFields
	if err != nil || json.Unmarshal(sealed, &stored) != nil || stored.Provider != "cloudflare" || stored.Fields["CF_DNS_API_TOKEN"] != token {
		t.Fatal("the sealed store did not return the saved Cloudflare credential")
	}
	// The name is the engine's: an administrator cannot change or remove it by hand.
	if _, err := secrets.Put(ctx, admin, auth.GlobalSecretScope, record, "other", ""); !errors.Is(err, auth.ErrBadSecretName) {
		t.Errorf("an administrator writes the engine's token by hand: %v", err)
	}

	select {
	case <-a.kick:
	default:
		t.Fatal("saving did not ask for a certificate")
	}
	a.attempt(ctx, true)
	if fake.issued != 1 || *loads != 1 || fake.provider == nil {
		t.Fatalf("after save: issued %d, loads %d, provider %v", fake.issued, *loads, fake.provider)
	}
	status, err := a.status(ctx)
	if err != nil || !status.Enabled || !status.TokenStored || status.LastIssuedAt == "" || status.LastError != "" {
		t.Fatalf("status = %+v, %v", status, err)
	}
	// The daily pass renews only when due.
	a.attempt(ctx, false)
	if fake.renewed != 0 || *loads != 1 {
		t.Errorf("not due: renewed %d, loads %d", fake.renewed, *loads)
	}
	fake.due = true
	a.attempt(ctx, false)
	if fake.renewed != 1 || *loads != 2 {
		t.Errorf("due: renewed %d, loads %d", fake.renewed, *loads)
	}
	// A failure is reported and changes nothing served.
	var diagnostics bytes.Buffer
	a.log = slog.New(slog.NewTextHandler(&diagnostics, nil))
	fake.fail = errors.New("the authority refused " + token)
	const wantFailure = "Could not obtain or install the certificate. Check the ACME directory, DNS provider settings and server address."
	for _, force := range []bool{true, false} {
		diagnostics.Reset()
		a.attempt(ctx, force)
		status, err = a.status(ctx)
		if err != nil || status.LastError != wantFailure || *loads != 2 {
			t.Errorf("force=%t: incorrect failure status or reload count", force)
		}
		// The console reads this JSON status. The CLI also renders its text form.
		body, err := json.Marshal(status)
		if err != nil {
			t.Fatal(err)
		}
		var console bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetOut(&console)
		if err := renderACME(cmd, body); err != nil {
			t.Fatal(err)
		}
		for name, output := range map[string]string{"server log": diagnostics.String(), "API response": string(body), "CLI": console.String()} {
			if !strings.Contains(output, wantFailure) || strings.Contains(output, token) {
				t.Errorf("force=%t: %s did not contain only the fixed failure", force, name)
			}
		}
	}
	var issuedEntries int
	if err := st.View(ctx, model.SystemTenantID, func(sc store.Scope) error {
		return sc.Audit().Walk(ctx, 0, func(e model.AuditEvent) error {
			if e.Action == "server.certificate.acme_issued" {
				issuedEntries++
			}
			if strings.Contains(fmt.Sprint(e.Meta), token) {
				t.Errorf("an audit entry holds the token: %s", e.Action)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if issuedEntries != 2 {
		t.Errorf("the system ledger has %d server.certificate.acme_issued entries, want 2", issuedEntries)
	}

	if err := a.disable(ctx, admin); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := secure.ReadACMESettings(a.settingsPath); found {
		t.Error("the settings are still saved after remove")
	}
	if _, stored, _ := secrets.Get(ctx, auth.GlobalSecretScope, record); stored {
		t.Error("the token is still stored after remove")
	}
	if err := a.disable(ctx, admin); err != nil {
		t.Errorf("a second remove = %v, want nothing to do", err)
	}
}

func TestServerACMESwitchesSealedFieldsWithTheirProvider(t *testing.T) {
	ctx := t.Context()
	a, _, store, _, _ := acmeEngine(t)
	principal := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), Superadmin: true}
	settings := secure.ACMESettings{Provider: "cloudflare", Email: "dns@example.test"}
	if err := a.save(ctx, principal, settings, "legacy-token-canary"); err != nil {
		t.Fatal(err)
	}
	previous := activeACMERecord(t, a)
	settings.Provider = "godaddy"
	if err := a.saveFields(ctx, principal, settings, nil); !errors.Is(err, api.ErrACMETokenRequired) {
		t.Fatalf("switch without credentials: %v", err)
	}
	if problem := secure.ACMEFieldProblem("godaddy", map[string]string{"GODADDY_API_KEY": "example"}); !strings.Contains(problem, "GODADDY_API_SECRET") {
		t.Fatalf("missing field: %q", problem)
	}
	fields := map[string]string{"GODADDY_API_KEY": "new-key-canary", "GODADDY_API_SECRET": "new-secret-canary"}
	if err := a.saveFields(ctx, principal, settings, fields); err != nil {
		t.Fatal(err)
	}
	status, err := a.status(ctx)
	if err != nil || !status.TokenStored || status.Provider != "godaddy" {
		t.Fatal("new provider credentials are not active")
	}
	raw, err := os.ReadFile(a.settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range fields {
		if strings.Contains(string(raw), secret) || strings.Contains(fmt.Sprint(status), secret) {
			t.Fatal("saved provider fields escaped the sealed store")
		}
	}
	if _, stored, err := store.Get(ctx, auth.GlobalSecretScope, previous); err != nil || stored {
		t.Fatal("previous provider credential retained")
	}
	if err := a.saveFields(ctx, principal, settings, nil); err != nil {
		t.Fatal(err)
	}
	if _, provider, problem := a.loadProvider(ctx); provider == nil || problem != acmeOK {
		t.Fatal("could not reopen the complete sealed credentials")
	}
	current := activeACMERecord(t, a)
	if err := a.disable(ctx, principal); err != nil {
		t.Fatal(err)
	}
	if _, stored, err := store.Get(ctx, auth.GlobalSecretScope, current); err != nil || stored {
		t.Fatal("removed provider credential retained")
	}
}

// In air-gap mode the engine builds no DNS provider whose library would connect past the fence, and
// the certificate's status says why.
func TestServerACMESaysThatAirgapModeDoesNotReachItsProvider(t *testing.T) {
	ctx := t.Context()
	a, fake, _, _, _ := acmeEngine(t)
	admin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), Superadmin: true}
	settings := secure.ACMESettings{Email: "it@corp.example", Provider: "route53"}
	fields := map[string]string{"AWS_ACCESS_KEY_ID": "dns-key-canary", "AWS_SECRET_ACCESS_KEY": "dns-secret-canary"}
	if err := a.saveFields(ctx, admin, settings, fields); err != nil {
		t.Fatal(err)
	}
	t.Setenv(airgap.EnvAirgap, "1")
	a.attempt(ctx, true)
	if status, err := a.status(ctx); err != nil || !strings.Contains(status.LastError, "Air-gap mode") || fake.provider != nil {
		t.Fatalf("status = %+v, %v; a provider was built: %t", status, err, fake.provider != nil)
	}
}

// Servers that share their data directory share the certificate: the one that leads renews it, and one
// that stands by does so only when nobody has for two days, as with a data directory of its own.
func TestAServerThatStandsByLeavesADueCertificateToTheOneThatLeads(t *testing.T) {
	ctx := t.Context()
	a, fake, _, st, _ := acmeEngine(t)
	admin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), Superadmin: true}
	if err := a.save(ctx, admin, secure.ACMESettings{Email: "it@corp.example", Provider: "cloudflare"}, "dns-provider-token-0123456789"); err != nil {
		t.Fatal(err)
	}
	fake.due = true
	server := &switchableElector{LeaderElector: st.Leader()}
	a.st = electedStore{Store: st, le: server}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name    string
		leads   bool
		left    time.Duration
		renewed int
	}{
		{"stands by, due today", false, secure.ACMERenewBefore - time.Hour, 0},
		{"leads, due today", true, secure.ACMERenewBefore - time.Hour, 1},
		{"stands by, due for three days", false, secure.ACMERenewBefore - 72*time.Hour, 1},
		{"stands by, expired", false, -time.Hour, 1},
	} {
		end := time.Now().Add(c.left)
		leaf := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: end.Add(-90 * 24 * time.Hour), NotAfter: end}
		der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, key.Public(), key)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(a.certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
			t.Fatal(err)
		}
		fake.renewed = 0
		server.active.Store(c.leads)
		a.attempt(ctx, false)
		if fake.renewed != c.renewed {
			t.Errorf("%s: renewed %d times, want %d", c.name, fake.renewed, c.renewed)
		}
	}
	if err := os.Remove(a.certPath); err != nil {
		t.Fatal(err)
	}
	fake.renewed = 0
	server.active.Store(false)
	if a.attempt(ctx, false); fake.renewed != 1 {
		t.Errorf("stands by, no certificate: renewed %d times, want 1", fake.renewed)
	}
}

func activeACMERecord(t *testing.T, a *serverACME) string {
	t.Helper()
	s, found, err := secure.ReadACMESettings(a.settingsPath)
	if err != nil || !found || s.Namespace.IsZero() || s.Generation.IsZero() {
		t.Fatal("no isolated ACME credential reference was saved")
	}
	return acmeCredentialName(s.Namespace, s.CredentialSlot)
}

func TestServerACMENodesKeepTheirOwnSealedDNSCredentials(t *testing.T) {
	ctx := t.Context()
	one, _, secrets, st, _ := acmeEngine(t)
	dir := t.TempDir()
	two := newServerACME(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"),
		func() string { return "two.example.test" }, secrets, nil, st, quietLog())
	admin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), Superadmin: true}
	cfg := secure.ACMESettings{Email: "admin@example.test", Provider: "cloudflare"}
	if err := one.save(ctx, admin, cfg, "first-node-canary"); err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{"second-node-canary", "second-node-rotated"} {
		if err := two.save(ctx, admin, cfg, other); err != nil {
			t.Fatal(err)
		}
		_, firstFields, firstFailure := one.readProviderFields(ctx)
		_, secondFields, secondFailure := two.readProviderFields(ctx)
		if firstFailure != acmeOK || secondFailure != acmeOK || firstFields["CF_DNS_API_TOKEN"] != "first-node-canary" || secondFields["CF_DNS_API_TOKEN"] != other {
			t.Fatal("two local configurations sharing a store mixed credentials")
		}
	}
	// Restoring the first node's settings over the second's directory must
	// refuse use, replacement and removal of the referenced credentials.
	first, _, err := secure.ReadACMESettings(one.settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := secure.ReadACMESettings(two.settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := secure.WriteACMESettings(two.settingsPath, first); err != nil {
		t.Fatal(err)
	}
	if _, fields, failure := two.readProviderFields(ctx); failure != acmeOpenCredential || fields != nil {
		t.Fatal("settings copied from another node opened its credential")
	}
	if err := two.save(ctx, admin, cfg, "replacement-canary"); err == nil {
		t.Fatal("settings copied from another node permitted a credential replacement")
	}
	if err := two.disable(ctx, admin); err == nil {
		t.Fatal("settings copied from another node permitted a credential deletion")
	}
	if err := secure.WriteACMESettings(two.settingsPath, second); err != nil {
		t.Fatal(err)
	}
	if err := two.disable(ctx, admin); err != nil {
		t.Fatal(err)
	}
	s, fields, failure := one.readProviderFields(ctx)
	if failure != acmeOK || fields["CF_DNS_API_TOKEN"] != "first-node-canary" {
		t.Fatal("removing the second node erased the first node’s credential")
	}
	// A stale settings backup can name a reused slot. Its generation must
	// match before any provider receives the sealed fields.
	s.Generation = model.NewID()
	if err := secure.WriteACMESettings(one.settingsPath, s); err != nil {
		t.Fatal(err)
	}
	if _, fields, failure := one.readProviderFields(ctx); failure != acmeOpenCredential || fields != nil {
		t.Fatal("a stale credential generation reached provider construction")
	}
}

func TestServerACMEReadsTheOriginalSealedCloudflareToken(t *testing.T) {
	ctx := t.Context()
	a, _, secrets, _, _ := acmeEngine(t)
	op, err := a.operator()
	if err != nil {
		t.Fatal(err)
	}
	const old = "original-cloudflare-canary"
	if _, err := secrets.Put(ctx, op, auth.GlobalSecretScope, secure.ACMETokenSecret, old, "Cloudflare"); err != nil {
		t.Fatal(err)
	}
	cfg := secure.ACMESettings{Email: "admin@example.test", Provider: "cloudflare"}
	if err := secure.WriteACMESettings(a.settingsPath, cfg); err != nil {
		t.Fatal(err)
	}
	if _, fields, failure := a.readProviderFields(ctx); failure != acmeOK || fields["CF_DNS_API_TOKEN"] != old {
		t.Fatal("the original installation could not open its existing Cloudflare token")
	}
	if err := a.saveFields(ctx, op, cfg, map[string]string{"CF_DNS_API_TOKEN": "new-cloudflare-canary"}); err != nil {
		t.Fatal(err)
	}
	if _, fields, failure := a.readProviderFields(ctx); failure != acmeOK || fields["CF_DNS_API_TOKEN"] == old {
		t.Fatal("replacement did not switch to the local credential")
	}
	got, err := secrets.ResolveACMEDNSCredential(ctx, op, secure.ACMETokenSecret)
	if err != nil || string(got) != old {
		t.Fatal("replacement changed the original token still referenced by another node")
	}
}

// Two nodes share one store and the deployment-wide token. Removing one node keeps the token
// for the other; a node that saves its own credentials stops reading the token, and removing
// that node erases only its records; retiring the token removes it for every node. Status
// names the remaining token and the nodes known to read it, never the value.
func TestServerACMELegacyTokenOutlivesOneNodeAndIsRetiredForAll(t *testing.T) {
	ctx := t.Context()
	a, _, secrets, st, _ := acmeEngine(t)
	dir := t.TempDir()
	b := newServerACME(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"),
		func() string { return "b.example.test" }, secrets, nil, st, quietLog())
	fakeB := &fakeIssuer{}
	b.issuer = func(_ secure.ACMESettings, dns challenge.Provider, _ string) acmeIssuer {
		fakeB.provider = dns
		return fakeB
	}
	op, err := a.operator()
	if err != nil {
		t.Fatal(err)
	}
	const legacy = "legacy-deployment-token-canary"
	if _, err := secrets.Put(ctx, op, auth.GlobalSecretScope, secure.ACMETokenSecret, legacy, "Cloudflare"); err != nil {
		t.Fatal(err)
	}
	cfg := secure.ACMESettings{Email: "admin@example.test", Provider: "cloudflare"}
	legacyNodes := func(want ...string) {
		t.Helper()
		got, err := a.status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(got)
		if strings.Contains(string(raw), legacy) {
			t.Fatal("status carries the deployment-wide token's value")
		}
		if got.LegacyToken == nil || got.LegacyToken.Name != secure.ACMETokenSecret || got.LegacyToken.StoredAt == "" ||
			got.LegacyToken.RetireCommand != api.ACMELegacyRetireCommand {
			t.Fatalf("status does not name the remaining deployment-wide token: %s", raw)
		}
		var addresses []string
		for _, n := range got.LegacyToken.Nodes {
			addresses = append(addresses, n.Address)
		}
		slices.Sort(addresses)
		if !slices.Equal(addresses, want) {
			t.Fatalf("status lists the nodes %v, want %v", addresses, want)
		}
	}
	readsLegacy := func(n *serverACME) bool {
		t.Helper()
		_, fields, failure := n.readProviderFields(ctx)
		return failure == acmeOK && fields["CF_DNS_API_TOKEN"] == legacy
	}
	for _, n := range []*serverACME{a, b} {
		if err := secure.WriteACMESettings(n.settingsPath, cfg); err != nil {
			t.Fatal(err)
		}
		if !readsLegacy(n) {
			t.Fatal("a node with the original settings could not read the deployment-wide token")
		}
	}
	legacyNodes("ai.corp.example", "b.example.test")

	// A removes: the token stays, B still issues with it, and A is no longer listed.
	if err := a.disable(ctx, op); err != nil {
		t.Fatal(err)
	}
	b.attempt(ctx, true)
	if fakeB.issued != 1 || !readsLegacy(b) {
		t.Fatal("removing one node stopped the other from issuing with the deployment-wide token")
	}
	legacyNodes("b.example.test")

	// A returns on the token, then saves its own credentials: it never reads the token again,
	// and removing it erases its own records only.
	if err := secure.WriteACMESettings(a.settingsPath, cfg); err != nil {
		t.Fatal(err)
	}
	if !readsLegacy(a) {
		t.Fatal("the node could not return to the deployment-wide token")
	}
	if err := a.saveFields(ctx, op, cfg, map[string]string{"CF_DNS_API_TOKEN": "node-a-own-canary"}); err != nil {
		t.Fatal(err)
	}
	own := activeACMERecord(t, a)
	for range 2 {
		if _, fields, failure := a.readProviderFields(ctx); failure != acmeOK || fields["CF_DNS_API_TOKEN"] != "node-a-own-canary" {
			t.Fatal("a migrated node did not read its own credentials")
		}
	}
	legacyNodes("b.example.test")
	if err := a.disable(ctx, op); err != nil {
		t.Fatal(err)
	}
	if _, stored, err := secrets.Get(ctx, auth.GlobalSecretScope, own); err != nil || stored {
		t.Fatal("removing the migrated node kept its own credentials")
	}
	b.attempt(ctx, true)
	if fakeB.issued != 2 || !readsLegacy(b) {
		t.Fatal("removing the migrated node took the deployment-wide token from the other node")
	}
	legacyNodes("b.example.test")

	// A migrates once more; retiring the token removes it for every node, and says which.
	if err := a.saveFields(ctx, op, cfg, map[string]string{"CF_DNS_API_TOKEN": "node-a-own-canary"}); err != nil {
		t.Fatal(err)
	}
	retired, err := b.retireLegacy(ctx, op)
	if err != nil || len(retired.Nodes) != 1 || retired.Nodes[0].Address != "b.example.test" {
		t.Fatalf("retirement = %+v, %v; want the one node that reads it", retired, err)
	}
	if _, stored, err := secrets.Get(ctx, auth.GlobalSecretScope, secure.ACMETokenSecret); err != nil || stored {
		t.Fatal("the deployment-wide token survived its retirement")
	}
	if _, fields, failure := b.readProviderFields(ctx); failure != acmeOpenCredential || fields != nil {
		t.Fatal("a node still opened the retired token")
	}
	if _, fields, failure := a.readProviderFields(ctx); failure != acmeOK || fields["CF_DNS_API_TOKEN"] != "node-a-own-canary" {
		t.Fatal("the retirement touched a node's own credentials")
	}
	if got, err := a.status(ctx); err != nil || got.LegacyToken != nil {
		t.Fatal("status still names a retired token")
	}
	all, err := secrets.List(ctx, auth.GlobalSecretScope)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range all {
		if strings.HasSuffix(v.Name, acmeLegacyUseSuffix) {
			t.Fatalf("the retirement left %s", v.Name)
		}
	}
	if _, err := b.retireLegacy(ctx, op); !errors.Is(err, api.ErrACMELegacyTokenAbsent) {
		t.Fatalf("a second retirement = %v, want ErrACMELegacyTokenAbsent", err)
	}
}
