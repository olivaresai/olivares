// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A PERSON'S AGENT USES A GRANTED SECRET, AND THE VALUE NEVER ENTERS THE
// SESSION. A person's agent uses what was granted with nothing to configure. A session behind
// the session proxy holds a stand-in in the
// secret's variable; the proxy asks the server at every use, and the server answers the
// value the store holds now only while the grant covers the person who started the session.

// newDoorHarness is newGrantHarness with every launch on a key from Providers: its
// sessions run behind the session proxy, where the server adds a granted secret.
func newDoorHarness(t *testing.T, dsn string) grantHarness {
	t.Helper()
	// A session on a key from Providers: an inference gateway on the node would refuse it.
	h := newGrantHarnessWith(t, dsn)
	keyRuntimeTestProfile(t, h.m, h.tenant)
	return h
}

// facturasDoorBinding is the binding a run keeps for the grant on Ivan, under variable, in
// a session the server adds the secret for.
func facturasDoorBinding(variable string) []SecretEnvRef {
	return []SecretEnvRef{{Env: variable, Secret: "env/facturas", Grant: facturas.ID, Host: facturas.Host}}
}

// doorOf is the session proxy's entry for env/facturas in a child's launch, or nil.
func doorOf(spec LaunchSpec) *egress.SecretDoor {
	if spec.NetworkPolicy == nil {
		return nil
	}
	for i := range spec.NetworkPolicy.Secrets {
		if spec.NetworkPolicy.Secrets[i].Name == "env/facturas" {
			return &spec.NetworkPolicy.Secrets[i]
		}
	}
	return nil
}

// requireStandIn fails unless the child holds a stand-in in variable, its proxy holds the
// entry for exactly that stand-in at the secret's address, and nothing the child was given
// carries the value in any form. It returns the stand-in.
func requireStandIn(t *testing.T, path string, spec LaunchSpec, variable string) string {
	t.Helper()
	standIn, has := specEnvValue(spec, variable)
	if !has || !strings.HasPrefix(standIn, secretStandInPrefix) || len(standIn) < len(secretStandInPrefix)+40 {
		t.Fatalf("%s: the child holds %q in %s, want a stand-in", path, standIn, variable)
	}
	door := doorOf(spec)
	if door == nil || door.Address != facturas.Host || door.StandInSHA256 != sha256.Sum256([]byte(standIn)) || door.Use == nil {
		t.Fatalf("%s: the session proxy holds no entry for that stand-in at %s", path, facturas.Host)
	}
	requireNoValue(t, path, spec)
	return standIn
}

// requireNoValue fails when anything the child was given carries the granted value, in any
// form the search knows.
func requireNoValue(t *testing.T, path string, spec LaunchSpec) {
	t.Helper()
	for _, e := range spec.Env {
		if form := holdsValue(e.Name+"="+e.Value, grantedCanary); form != "" {
			t.Fatalf("%s: the variable %s of the child carries the value (as %s)", path, e.Name, form)
		}
	}
	for _, where := range append([]string{spec.Program, spec.Dir}, spec.Args...) {
		if form := holdsValue(where, grantedCanary); form != "" {
			t.Fatalf("%s: the child's program, folder or arguments carry the value (as %s)", path, form)
		}
	}
	if spec.NetworkPolicy != nil {
		// What travels to the helper in its arguments.
		raw, err := json.Marshal(spec.NetworkPolicy)
		if err != nil {
			t.Fatal(err)
		}
		if form := holdsValue(string(raw), grantedCanary); form != "" || strings.Contains(string(raw), secretStandInPrefix) {
			t.Fatalf("%s: the policy the helper receives carries the value or a stand-in: %s", path, raw)
		}
	}
}

// requireNoStandIn fails when the child holds the secret's variable or its proxy an entry.
func requireNoStandIn(t *testing.T, path string, spec LaunchSpec, variable string) {
	t.Helper()
	if value, has := specEnvValue(spec, variable); has {
		t.Fatalf("%s: the child holds %s = %q, want no variable", path, variable, value)
	}
	if doorOf(spec) != nil {
		t.Fatalf("%s: the session proxy holds an entry for the secret", path)
	}
	requireNoValue(t, path, spec)
}

// eventsOf are the run's ledger entries that begin with prefix.
func eventsOf(t *testing.T, m *Module, tenant model.TenantID, runRef, prefix string) []string {
	t.Helper()
	var out []string
	for _, e := range runEventDetails(t, m, tenant, runRef) {
		if strings.HasPrefix(e, prefix) {
			out = append(out, e)
		}
	}
	return out
}

// A person who is not an administrator starts a session on a provider the administrators
// added. The secret they were granted is used through the server: the child holds a
// stand-in, the proxy's entry answers the stored value at each use, the run and the record
// name the secret, the grant and the address, the first use is one entry, and nothing the
// engine stored, answered, showed or gave the child carries the value. A colleague's
// session holds nothing.
func TestGrantedSecretIsAStandInBehindTheSessionProxy(t *testing.T) {
	ctx := context.Background()
	dsn := ":memory:"
	if dir := os.Getenv("OLIVARES_SECRET_SEARCH_DIR"); dir != "" {
		dsn = filepath.Join(dir, "engine-door.db")
	}
	h := newDoorHarness(t, dsn)

	dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
	if err != nil {
		t.Fatalf("a launch by the person the secret was granted to: %v", err)
	}
	spec := h.fr.lastSpec()
	standIn := requireStandIn(t, "create", spec, "FACTURAS_TOKEN")
	if len(dto.SecretEnv) != 0 || !reflect.DeepEqual(dto.SecretGrants, facturasDoorBinding("FACTURAS_TOKEN")) || dto.SecretGrantNotice != "" {
		t.Fatalf("the run names secret_env %+v, secret_grants %+v and says %q; want the grant's binding with its address, and no sentence", dto.SecretEnv, dto.SecretGrants, dto.SecretGrantNotice)
	}
	launched := "secret_grants FACTURAS_TOKEN<-env/facturas via grant " + facturas.ID + " (delivered through the server at " + facturas.Host + ")"
	if events := strings.Join(runEventDetails(t, h.m, h.tenant, dto.RunRef), "\n"); !strings.Contains(events, launched) {
		t.Fatalf("the ledger does not record the grant and where the server adds the secret:\n%s", events)
	}
	// A session the server adds a secret for was not given one: its activity stays readable.
	rec, err := h.m.loadRun(ctx, h.tenant, dto.RunRef)
	if err != nil {
		t.Fatal(err)
	}
	if givenSecrets(rec) {
		t.Fatalf("a session that holds a stand-in reads as given a secret (row %s)", rec.String(colRunSecretEnv))
	}

	// Each use: the value as the store holds it, and one entry for the first.
	door := doorOf(spec)
	if n := len(eventsOf(t, h.m, h.tenant, dto.RunRef, "secret_used")); n != 0 {
		t.Fatalf("%d uses are in the record before any request was made", n)
	}
	for i := 0; i < 3; i++ {
		value, refusal := door.Use(ctx)
		if refusal != "" || string(value) != grantedCanary {
			t.Fatalf("use %d answers a value of %d bytes and %q, want the stored value", i+1, len(value), refusal)
		}
	}
	used := eventsOf(t, h.m, h.tenant, dto.RunRef, "secret_used")
	if want := "secret_used: secret_used FACTURAS_TOKEN<-env/facturas via grant " + facturas.ID + " at " + facturas.Host; len(used) != 1 || used[0] != want {
		t.Fatalf("three uses left %q in the record, want the first use alone: %q", used, want)
	}

	// IT replaces the value in one place: the next use carries it, with nothing changed in
	// the session.
	const replaced = "fct_LEAKCANARY_replaced_value_9876543210"
	h.vault.mu.Lock()
	h.vault.values[h.tenant.String()+"|env/facturas"] = replaced
	h.vault.mu.Unlock()
	if value, refusal := door.Use(ctx); refusal != "" || string(value) != replaced {
		t.Fatalf("the use after the secret was replaced answers %d bytes and %q, want the new value", len(value), refusal)
	}
	if again, _ := specEnvValue(h.fr.lastSpec(), "FACTURAS_TOKEN"); again != standIn || launchCount(h.fr) != 1 {
		t.Fatal("replacing the secret changed the session or started another")
	}
	h.vault.mu.Lock()
	h.vault.values[h.tenant.String()+"|env/facturas"] = grantedCanary
	h.vault.mu.Unlock()

	// The agent prints its environment, and a service repeats the credential: neither the
	// stand-in nor the value reaches what the engine stores and shows.
	dump, _ := json.Marshal("FACTURAS_TOKEN=" + standIn + "\nanswer: " + grantedCanary)
	proc := h.fr.lastProc()
	proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"user","message":{"content":[{"type":"tool_result","content":` + string(dump) + `}]}}`)}
	proc.out <- OutputFrame{Stream: streamStderr, Data: []byte("FACTURAS_TOKEN=" + standIn + " " + grantedCanary)}
	live, ok := h.m.rt.getLive(h.tenant, dto.RunRef)
	if !ok {
		t.Fatal("expected a live run")
	}
	shown := func() string {
		var out strings.Builder
		for _, f := range live.ring.readFrom(0).frames {
			out.Write(f.Data)
			out.WriteByte('\n')
		}
		return out.String()
	}
	waitFor(t, "both frames in the stored output", func() bool { return strings.Count(shown(), "[secret env/facturas]") >= 4 })
	if out := shown(); strings.Contains(out, standIn) || holdsValue(out, grantedCanary) != "" {
		t.Fatalf("the stored output carries the stand-in or the value:\n%s", out)
	}

	// A colleague who was granted nothing: no variable, no entry, nothing said.
	colleague, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.luis))
	if err != nil {
		t.Fatalf("a launch by a person who was granted nothing: %v", err)
	}
	requireNoStandIn(t, "a colleague's session", h.fr.lastSpec(), "FACTURAS_TOKEN")
	if len(colleague.SecretGrants) != 0 || colleague.SecretGrantNotice != "" {
		t.Fatalf("a colleague's run names %+v and says %q, want neither", colleague.SecretGrants, colleague.SecretGrantNotice)
	}
	if n := len(eventsOf(t, h.m, h.tenant, colleague.RunRef, "secret_")); n != 0 {
		t.Fatalf("a colleague's run has %d entries about a secret", n)
	}

	// Everything the engine stored, answered or gave either child, searched for every form.
	rec, err = h.m.loadRun(ctx, h.tenant, dto.RunRef)
	if err != nil {
		t.Fatal(err)
	}
	stored := map[string]any{"run": dto, "row": rec, "events": runEventDetails(t, h.m, h.tenant, dto.RunRef), "shown": shown(),
		"launched": map[string]any{"program": spec.Program, "dir": spec.Dir, "args": spec.Args, "env": spec.Env}}
	raw, _ := json.Marshal(stored)
	for _, value := range []string{grantedCanary, replaced} {
		if form := holdsValue(string(raw), value); form != "" {
			t.Fatalf("what the engine stored, answered, showed or gave the child carries a value (as %s)", form)
		}
	}
	// The stand-in is in the child's variable and nowhere the engine stores or answers.
	delete(stored, "launched")
	raw, _ = json.Marshal(stored)
	if strings.Contains(string(raw), standIn) {
		t.Fatal("what the engine stored, answered or showed carries the stand-in")
	}
	keepForSecretSearch(t, "granted-secret-door", stored)
}

// IT replaces a granted secret while a session lives (IT replaces a secret in one place and
// nobody else changes anything), and the session's next use
// carries the new value. That use is in the record with the person and the session
// (journey 8: «every use of … a secret is in the record»), and so is a later return to an
// earlier value; repeated uses of one value stay one entry. No entry carries a value in any
// form.
func TestAUseOfAReplacedSecretIsInTheRecord(t *testing.T) {
	ctx := context.Background()
	h := newDoorHarness(t, ":memory:")
	dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
	if err != nil {
		t.Fatalf("a launch by the person the secret was granted to: %v", err)
	}
	door := doorOf(h.fr.lastSpec())
	if door == nil {
		t.Fatal("the session proxy holds no entry for the granted secret")
	}
	storeValue := func(value string) {
		h.vault.mu.Lock()
		h.vault.values[h.tenant.String()+"|env/facturas"] = value
		h.vault.mu.Unlock()
	}
	useThrice := func(want string) {
		t.Helper()
		for i := 0; i < 3; i++ {
			value, refusal := door.Use(ctx)
			if refusal != "" || string(value) != want {
				t.Fatalf("a use answers %d bytes and %q, want the stored value", len(value), refusal)
			}
		}
	}
	first := "secret_used: secret_used FACTURAS_TOKEN<-env/facturas via grant " + facturas.ID + " at " + facturas.Host
	replacedEntry := first + secretReplacedNote

	useThrice(grantedCanary)
	const replaced = "fct_LEAKCANARY_rotated_value_0123456789"
	storeValue(replaced)
	useThrice(replaced)
	if used := eventsOf(t, h.m, h.tenant, dto.RunRef, "secret_used"); !reflect.DeepEqual(used, []string{first, replacedEntry}) {
		t.Fatalf("uses before and after the secret was replaced left\n%q\nin the record, want\n%q", used, []string{first, replacedEntry})
	}
	storeValue(grantedCanary)
	useThrice(grantedCanary)
	if used := eventsOf(t, h.m, h.tenant, dto.RunRef, "secret_used"); !reflect.DeepEqual(used, []string{first, replacedEntry, replacedEntry}) {
		t.Fatalf("a return to the earlier value left\n%q\nin the record, want a third entry", used)
	}
	actors := eventActors(t, h.m, h.tenant, dto.RunRef, "secret_used")
	if len(actors) != 3 || slices.ContainsFunc(actors, func(a string) bool { return a != h.ivan.Actor() }) {
		t.Fatalf("the entries name %q, want the person who started the session each time", actors)
	}
	raw, _ := json.Marshal(runEventDetails(t, h.m, h.tenant, dto.RunRef))
	for _, value := range []string{grantedCanary, replaced} {
		if form := holdsValue(string(raw), value); form != "" {
			t.Fatalf("the record carries a value of the secret (as %s)", form)
		}
	}
}

// The grant is asked at every use. One that expired or was removed, an address that changed
// since the session started, grants that cannot be read and a store that cannot open the
// value each refuse the next use with one sentence, open no value where the grant does not
// stand, and leave one entry for each reason, never one per request.
func TestExpiredGrantRefusesTheNextUse(t *testing.T) {
	ctx := context.Background()
	h := newDoorHarness(t, ":memory:")
	dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
	if err != nil {
		t.Fatal(err)
	}
	door := doorOf(h.fr.lastSpec())
	if door == nil {
		t.Fatal("the session proxy holds no entry for the secret")
	}
	if _, refusal := door.Use(ctx); refusal != "" {
		t.Fatalf("a use while the grant stands is refused: %q", refusal)
	}
	opens := func() int {
		n := 0
		for _, name := range h.watched.openedNames() {
			if name == "env/facturas" {
				n++
			}
		}
		return n
	}
	refused := func(what, want string) {
		t.Helper()
		before := opens()
		for i := 0; i < 2; i++ {
			value, refusal := door.Use(ctx)
			if len(value) != 0 || !strings.Contains(refusal, "env/facturas") || !strings.Contains(refusal, want) ||
				!strings.Contains(refusal, "did not add it to this request") || holdsValue(refusal, grantedCanary) != "" {
				t.Fatalf("a use when %s answers %d bytes and %q, want no value and the sentence that says %q", what, len(value), refusal, want)
			}
		}
		if what != "the store cannot open the value" && what != "the store holds no value" && opens() != before {
			t.Fatalf("a use when %s opened the value", what)
		}
	}

	// The sweep removed an expired grant, an administrator removed it, the person left the
	// group it was made to: the question the launch asked no longer names the secret.
	h.grants.set(h.ivan)
	refused("the grant ended", "no longer granted to the person who started this session")
	h.grants.set(h.ivan, facturas)
	if _, refusal := door.Use(ctx); refusal != "" {
		t.Fatalf("a use after the secret was granted again is refused: %q", refusal)
	}

	moved := facturas
	moved.Host = "https://facturas-new.lab.example"
	h.grants.set(h.ivan, moved)
	refused("the address changed", "address of env/facturas changed since this session started")
	h.grants.set(h.ivan, facturas)

	h.grants.mu.Lock()
	h.grants.err = errors.New("store offline")
	h.grants.mu.Unlock()
	refused("the grants cannot be read", "could not read whether")
	h.grants.mu.Lock()
	h.grants.err = nil
	h.grants.mu.Unlock()

	h.vault.mu.Lock()
	delete(h.vault.values, h.tenant.String()+"|env/facturas")
	h.vault.mu.Unlock()
	refused("the store holds no value", "holds no value for env/facturas now")
	h.vault.mu.Lock()
	h.vault.values[h.tenant.String()+"|env/facturas"] = "two\nlines-of-a-value"
	h.vault.mu.Unlock()
	refused("the store cannot open the value", "line break")
	h.vault.mu.Lock()
	h.vault.values[h.tenant.String()+"|env/facturas"] = grantedCanary
	h.vault.mu.Unlock()

	got := eventsOf(t, h.m, h.tenant, dto.RunRef, "secret_refused")
	binding := "secret_refused: secret_refused FACTURAS_TOKEN<-env/facturas via grant " + facturas.ID + " at " + facturas.Host + ": "
	want := []string{binding + "no longer granted", binding + "its address changed", binding + "the grants could not be read",
		binding + "the store holds no value", binding + "its value cannot travel in a header"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the refused uses left\n%q\nin the record, want one entry for each reason:\n%q", got, want)
	}
	if used := eventsOf(t, h.m, h.tenant, dto.RunRef, "secret_used"); len(used) != 1 {
		t.Fatalf("the record holds %d first uses, want one", len(used))
	}
	// A use that cannot be recorded is refused: no use of a secret is ahead of its entry.
	unrecorded := &secretDoors{m: h.m, tenant: h.tenant, runRef: "no-such-run", granted: h.m.askGrantedSecrets(h.tenant, h.ivan),
		used: map[string][sha256.Size]byte{}, told: map[string]bool{}}
	value, refusal := unrecorded.use(secretDoor{ref: facturasDoorBinding("FACTURAS_TOKEN")[0]})(ctx)
	if len(value) != 0 || !strings.Contains(refusal, "could not record this use of env/facturas") {
		t.Fatalf("a use whose entry cannot be written answers %d bytes and %q, want no value and the sentence", len(value), refusal)
	}
}

// The launch's binding, the first use and a refused use are written through the run's own
// store on each backend the run has: SQLite, and PostgreSQL where a server is configured.
// The row keeps the address and no value, the record holds one entry for the first use and
// one for a refusal, and a resume reads the stored binding back and mints a new stand-in.
func TestGrantedSecretUseAndItsRecordOnEachBackend(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			ctx := context.Background()
			fr := &fakeRunner{initSID: "door-" + be.name}
			vault := newFakeVault()
			grants := &fakeSecretGrants{by: map[model.ID][]GrantedSecret{}}
			m, st, _ := openProfiledRuntime(t, be, WithRunner(fr), WithCredentialSource(staticCred()),
				WithProviderSecretVault(vault), WithSessionSecretGrants(grants))
			m.UseSecretHostLookup(facturasLookup)
			tenant := ensureTenant(t, st, "door-"+be.name)
			vault.values[tenant.String()+"|env/facturas"] = grantedCanary
			ivan := auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}
			grants.set(ivan, facturas)
			asks := callerAsks{secretEnv: func() bool { return false }, attachesSecrets: func() bool { return false },
				grantedSecrets: m.askGrantedSecrets(tenant, ivan)}
			run, err := m.createRun(ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, PermissionMode: "default",
				Actor: ivan.Actor(), ActorKind: ivan.ActorKind(), ProviderProfileRef: keyRuntimeTestProfile(t, m, tenant), asks: asks})
			if err != nil {
				t.Fatalf("a launch by the person the secret was granted to: %v", err)
			}
			first := requireStandIn(t, "create", fr.lastSpec(), "FACTURAS_TOKEN")
			rec, err := m.loadRun(ctx, tenant, run.RunRef)
			if err != nil {
				t.Fatal(err)
			}
			stored := rec.String(colRunSecretEnv)
			if !strings.Contains(stored, `"host":"`+facturas.Host+`"`) || strings.Contains(stored, secretStandInPrefix) || holdsValue(stored, grantedCanary) != "" {
				t.Fatalf("the run row keeps %s, want the binding with its address and neither a stand-in nor the value", stored)
			}
			door := doorOf(fr.lastSpec())
			for i := 0; i < 2; i++ {
				if value, refusal := door.Use(ctx); refusal != "" || string(value) != grantedCanary {
					t.Fatalf("use %d answers %d bytes and %q, want the stored value", i+1, len(value), refusal)
				}
			}
			grants.set(ivan)
			if value, refusal := door.Use(ctx); len(value) != 0 || !strings.Contains(refusal, "no longer granted") {
				t.Fatalf("a use after the grant ended answers %d bytes and %q, want the refusal", len(value), refusal)
			}
			if used, refused := eventsOf(t, m, tenant, run.RunRef, "secret_used"), eventsOf(t, m, tenant, run.RunRef, "secret_refused"); len(used) != 1 || len(refused) != 1 {
				t.Fatalf("the record holds %d first uses and %d refusals, want one of each: %q %q", len(used), len(refused), used, refused)
			}
			// A resume reads the binding the row kept, asks again, and holds a new stand-in.
			grants.set(ivan, facturas)
			waitFor(t, "conversation id", func() bool { d, _ := m.getRun(ctx, tenant, run.RunRef); return d.ClaudeSessionID != "" })
			if _, err := m.stopRun(ctx, tenant, run.RunRef, ivan.Actor(), ivan.ActorKind()); err != nil {
				t.Fatal(err)
			}
			resumed, err := m.resumeRunAsCaller(ctx, tenant, run.RunRef, ivan.Actor(), ivan.ActorKind(), "", asks)
			if err != nil {
				t.Fatalf("the person's own resume: %v", err)
			}
			if second := requireStandIn(t, "resume", fr.lastSpec(), "FACTURAS_TOKEN"); second == first {
				t.Fatal("the resumed session holds the stand-in of the launch before it")
			}
			if !reflect.DeepEqual(resumed.SecretGrants, facturasDoorBinding("FACTURAS_TOKEN")) {
				t.Fatalf("the resumed run names %+v, want the binding with its address", resumed.SecretGrants)
			}
		})
	}
}

// refusingVault is the sealed store, unable to open what refuse names.
type refusingVault struct {
	ProviderSecretVault
	mu     sync.Mutex
	refuse map[string]error
}

func (v *refusingVault) Open(ctx context.Context, tenant model.TenantID, locator string) ([]byte, error) {
	v.mu.Lock()
	err := v.refuse[locator]
	v.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return v.ProviderSecretVault.Open(ctx, tenant, locator)
}

// With the store unable to open the secret, the launch
// is refused with one plain sentence, and nothing falls back to another way in. A value the
// server could not add to a request header, or withhold from the output, refuses too. No
// child starts and no sentence carries the value.
func TestStoreThatCannotOpenAGrantedSecretRefusesTheLaunch(t *testing.T) {
	ctx := context.Background()
	h := newDoorHarness(t, ":memory:")
	vault := &refusingVault{ProviderSecretVault: h.watched, refuse: map[string]error{}}
	h.m.rt.ProviderVault = vault
	set := func(value string) {
		h.vault.mu.Lock()
		defer h.vault.mu.Unlock()
		if value == "" {
			delete(h.vault.values, h.tenant.String()+"|env/facturas")
		} else {
			h.vault.values[h.tenant.String()+"|env/facturas"] = value
		}
	}
	for _, tc := range []struct {
		name   string
		break_ func()
		status int
		want   string
	}{
		{"the store cannot open it", func() { vault.refuse["env/facturas"] = errors.New("unseal: wrong key") }, http.StatusServiceUnavailable, "could not open env/facturas"},
		{"the store holds no value", func() { set("") }, http.StatusConflict, "holds no value for it"},
		{"a value too short to withhold", func() { set("short") }, http.StatusConflict, "too short to withhold"},
		{"a value with a line break", func() { set("first-line-of-it\nsecond-line-of-it") }, http.StatusConflict, "line break"},
		{"a value that shares text with its mark", func() { set("xx[secret env/facturas]xx") }, http.StatusConflict, "shares text with the mark"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault.mu.Lock()
			clear(vault.refuse)
			vault.mu.Unlock()
			set(grantedCanary)
			tc.break_()
			before := launchCount(h.fr)
			_, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
			if statusOf(err) != tc.status || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "the session did not start") {
				t.Fatalf("a launch when %s = %v, want %d with a sentence that says %q", tc.name, err, tc.status, tc.want)
			}
			if !strings.Contains(err.Error(), "administrator") {
				t.Fatalf("the refusal does not say what to do next: %v", err)
			}
			if launchCount(h.fr) != before {
				t.Fatal("a refused launch reached the runner")
			}
		})
	}
	// The same person's colleague, granted nothing, starts as before.
	if _, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.luis)); err != nil {
		t.Fatalf("a launch by a person who was granted nothing: %v", err)
	}
}

// The address is the root of where the value goes. One that resolves to this server, to
// loopback, to a link-local address or to a metadata service, or that does not resolve, is
// not delivered: the session starts with no variable and the run says why. The registration
// reads the same rule and refuses a name that does not resolve, with one answer; the
// session's start judges again, because a name can stop resolving between the two.
func TestSecretAddressTheServerNeverSendsToIsNotDelivered(t *testing.T) {
	ctx := context.Background()
	h := newDoorHarness(t, ":memory:")
	for name, lookup := range map[string]func(context.Context, string) ([]net.IP, error){
		"loopback":     func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("127.0.0.1")}, nil },
		"a link-local": func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("169.254.169.254")}, nil },
		"a metadata":   func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("100.100.100.200")}, nil },
		"one of two refuse": func(context.Context, string) ([]net.IP, error) {
			return []net.IP{facturasAddress, net.ParseIP("::1")}, nil
		},
		"no address": func(context.Context, string) ([]net.IP, error) { return nil, errors.New("no such host") },
	} {
		t.Run(name, func(t *testing.T) {
			h.m.UseSecretHostLookup(lookup)
			before := len(h.watched.openedNames())
			dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
			if err != nil {
				t.Fatalf("a launch whose granted secret has an address the server never sends to: %v", err)
			}
			requireNoStandIn(t, name, h.fr.lastSpec(), "FACTURAS_TOKEN")
			want := facturasDoorBinding("FACTURAS_TOKEN")
			want[0].Withheld = secretWithheldAddress
			if !reflect.DeepEqual(dto.SecretGrants, want) || !strings.Contains(dto.SecretGrantNotice, "env/facturas") ||
				!strings.Contains(dto.SecretGrantNotice, "ask an administrator to check the address") {
				t.Fatalf("the run names %+v and says %q, want the binding with its reason and the sentence", dto.SecretGrants, dto.SecretGrantNotice)
			}
			if opened := h.watched.openedNames()[before:]; slices.Contains(opened, "env/facturas") {
				t.Fatal("a launch that delivers nothing opened the secret's value")
			}
		})
	}
	h.m.UseSecretHostLookup(func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("127.0.0.1")}, nil })
	for address, refused := range map[string]bool{
		"https://facturas.lab.example": true, "https://localhost": true, "https://127.0.0.1:8443": true, "https://[::1]": true,
		"https://169.254.169.254": true, "http://facturas.lab.example": true, "https://10.20.30.40": false, "https://93.184.216.40:8443": false,
	} {
		if got := h.m.SecretAddressProblem(ctx, address); (got != "") != refused {
			t.Errorf("registering %s answers %q, want refused = %v", address, got, refused)
		}
	}
	// A name that does not resolve is refused where it is registered, and the answer is
	// the one a name that resolves to this server gets: it tells the person who typed it
	// to check the name, and nothing about which names exist on the server's network.
	onThisServer := h.m.SecretAddressProblem(ctx, "https://mistyped.lab.example")
	h.m.UseSecretHostLookup(func(context.Context, string) ([]net.IP, error) { return nil, errors.New("no such host") })
	mistyped := h.m.SecretAddressProblem(ctx, "https://mistyped.lab.example")
	if mistyped == "" || mistyped != onThisServer || mistyped != h.m.SecretAddressProblem(ctx, "https://127.0.0.1:8443") ||
		mistyped != h.m.SecretAddressProblem(ctx, "https://localhost") {
		t.Errorf("registering a name that does not resolve answers %q and one on this server %q, want one answer for every refused address", mistyped, onThisServer)
	}
	if !strings.Contains(mistyped, "does not resolve from this server to an address a secret may be used at") {
		t.Errorf("the registration's answer is %q, want the sentence that says what to check", mistyped)
	}
}

// A process that is not the session's tool holds no stand-in, and its proxy no entry: the
// folder's setup command, the sandbox check and a companion get the session's destinations
// without its secrets.
func TestHelperProcessesHoldNoSecretDoor(t *testing.T) {
	h := newDoorHarness(t, ":memory:")
	if _, err := createProfiledTestRun(t, h.m, context.Background(), h.tenant, h.launchAs(h.ivan)); err != nil {
		t.Fatal(err)
	}
	spec := h.fr.lastSpec()
	requireStandIn(t, "the session's tool", spec, "FACTURAS_TOKEN")
	stripped := withoutHeldKey(spec.NetworkPolicy)
	if stripped == spec.NetworkPolicy || len(stripped.Secrets) != 0 || len(stripped.ProviderKey) != 0 {
		t.Fatal("a helper's policy holds the session's secret entries or its provider key")
	}
	if !slices.Equal(stripped.Providers, spec.NetworkPolicy.Providers) {
		t.Fatalf("a helper's policy reaches %v, want the session's own %v", stripped.Providers, spec.NetworkPolicy.Providers)
	}
	companion := companionSpec(spec)
	if companion.NetworkPolicy == nil || len(companion.NetworkPolicy.Secrets) != 0 {
		t.Fatal("a companion's proxy holds a secret entry")
	}
	if _, has := specEnvValue(companion, "FACTURAS_TOKEN"); has {
		t.Fatal("a companion holds the secret's variable")
	}
	only := &egress.Policy{Providers: []string{"https://api.example"}, Secrets: spec.NetworkPolicy.Secrets}
	if got := withoutHeldKey(only); got == only || len(got.Secrets) != 0 {
		t.Fatal("a policy with secrets and no provider key keeps its entries for a helper")
	}
}

// A stand-in the session sends where the server does not add the secret is a finding on
// the session that names the secret and the host, never the stand-in.
func TestStandInSentElsewhereIsAFindingOnTheSession(t *testing.T) {
	ctx := context.Background()
	h := newDoorHarness(t, ":memory:")
	dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
	if err != nil {
		t.Fatal(err)
	}
	spec := h.fr.lastSpec()
	standIn := requireStandIn(t, "create", spec, "FACTURAS_TOKEN")
	if spec.NetworkPolicy.OnRefusal == nil {
		t.Fatal("the session proxy of a session that holds a stand-in reports no refusal")
	}
	if err := spec.NetworkPolicy.OnRefusal(egress.Refusal{Host: "api.anthropic.com", Header: "header", Token: true, Secret: "env/facturas"}); err != nil {
		t.Fatal(err)
	}
	var titles []string
	if err := h.m.Data.View(ctx, h.tenant, func(sc store.Scope) error {
		found, _, err := sc.Findings().List(ctx, model.Query{Filters: []model.Filter{eq("kind", "egress"), eq("source", Name)}, Limit: 10})
		for _, f := range found {
			titles = append(titles, f.Title)
			if f.Metadata["secret"] != "env/facturas" || f.Metadata["run_ref"] != dto.RunRef {
				t.Errorf("the finding's metadata is %v, want the secret's name and the session", f.Metadata)
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(titles) != 1 || !strings.Contains(titles[0], "the stand-in of env/facturas") || !strings.Contains(titles[0], "api.anthropic.com") || strings.Contains(titles[0], standIn) {
		t.Fatalf("the findings are %q, want one that names the secret and the host and not the stand-in", titles)
	}
}

// eventActors are the actors of the run's ledger entries that begin with prefix.
func eventActors(t *testing.T, m *Module, tenant model.TenantID, runRef, prefix string) []string {
	t.Helper()
	var actors []string
	if err := m.Data.View(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runEventKind)
		if err != nil {
			return err
		}
		records, _, err := repo.List(context.Background(), model.Query{Filters: []model.Filter{eq(colEvRunRef, runRef)}, Limit: 100})
		for _, ev := range records {
			if strings.HasPrefix(ev.String(colEvEvent)+": "+ev.String(colEvDetail), prefix) {
				actors = append(actors, ev.String(colEvActor))
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return actors
}

// A session's granted secrets are its launcher's, whoever resumes it. Luis may steer other
// people's sessions (the Business edition's port; this assembly answers 501 before this
// function, so the test of the wired path belongs to the Business edition) and was granted
// env/deploy. He resumes the session Ivan started: it holds a stand-in for Ivan's secret
// and none for his, each use is served on Ivan's grant and recorded under Ivan, and the
// resume's own entry names Luis. Once Ivan's grant is gone, Luis's next resume drops the
// binding and says why.
func TestAResumeByAnotherPersonAsksTheLaunchersGrants(t *testing.T) {
	ctx := context.Background()
	h := newDoorHarness(t, ":memory:")
	deploy := GrantedSecret{ID: "0190aaaa-0000-7000-8000-00000000f0d1", Secret: "env/deploy", Env: "DEPLOY_TOKEN", Host: facturas.Host}
	h.vault.values[h.tenant.String()+"|env/deploy"] = secretCanary
	h.grants.set(h.luis, deploy)
	h.fr.initSID = "door-another-person"
	launch := h.launchAs(h.ivan)
	// The run row names its launcher's account, as a launch through the API stamps it.
	launch.queuedCredential = auth.QueuedCredential{UserID: h.ivan.UserID}
	run, err := createProfiledTestRun(t, h.m, ctx, h.tenant, launch)
	if err != nil {
		t.Fatal(err)
	}
	requireStandIn(t, "Ivan's launch", h.fr.lastSpec(), "FACTURAS_TOKEN")
	if rec, err := h.m.loadRun(ctx, h.tenant, run.RunRef); err != nil || runLauncher(rec).User != h.ivan.UserID.String() {
		t.Fatalf("the run does not name Ivan as its launcher: %+v %v", runLauncher(rec), err)
	}
	waitFor(t, "conversation id", func() bool { d, _ := h.m.getRun(ctx, h.tenant, run.RunRef); return d.ClaudeSessionID != "" })
	stopAs := func(p auth.Principal) {
		t.Helper()
		if _, err := h.m.stopRun(ctx, h.tenant, run.RunRef, p.Actor(), p.ActorKind()); err != nil {
			t.Fatal(err)
		}
	}
	stopAs(h.ivan)
	opened := len(h.watched.openedNames())

	resumed, err := h.m.resumeRunAsCaller(ctx, h.tenant, run.RunRef, h.luis.Actor(), h.luis.ActorKind(), "", h.asksOf(h.luis, false))
	if err != nil {
		t.Fatalf("Luis's resume of Ivan's session: %v", err)
	}
	spec := h.fr.lastSpec()
	requireStandIn(t, "Luis's resume of Ivan's session", spec, "FACTURAS_TOKEN")
	if value, has := specEnvValue(spec, "DEPLOY_TOKEN"); has {
		t.Fatalf("Ivan's session holds DEPLOY_TOKEN = %q, a secret granted to the person who resumed it", value)
	}
	if n := len(spec.NetworkPolicy.Secrets); n != 1 {
		t.Fatalf("the session proxy holds %d secret entries, want only Ivan's", n)
	}
	if !reflect.DeepEqual(resumed.SecretGrants, facturasDoorBinding("FACTURAS_TOKEN")) || resumed.SecretGrantNotice != "" {
		t.Fatalf("the resumed run names %+v and says %q, want Ivan's binding and no sentence", resumed.SecretGrants, resumed.SecretGrantNotice)
	}
	if slices.Contains(h.watched.openedNames()[opened:], "env/deploy") {
		t.Fatal("Luis's resume of Ivan's session opened the value of Luis's secret")
	}
	// The use is served on Ivan's grant, and its entry names Ivan.
	if value, refusal := doorOf(spec).Use(ctx); refusal != "" || string(value) != grantedCanary {
		t.Fatalf("a use in Ivan's session resumed by Luis = %q, want Ivan's secret served", refusal)
	}
	if used := eventActors(t, h.m, h.tenant, run.RunRef, "secret_used: secret_used FACTURAS_TOKEN<-env/facturas"); len(used) != 1 || used[0] != h.ivan.Actor() {
		t.Fatalf("the use is recorded under %v, want once under Ivan (%s), the person whose grant it is", used, h.ivan.Actor())
	}
	for _, e := range runEventDetails(t, h.m, h.tenant, run.RunRef) {
		if strings.Contains(e, "env/deploy") || strings.Contains(e, "no longer granted") {
			t.Fatalf("the run's record says %q after Luis's resume: it names his secret, or drops Ivan's while Ivan's grant stands", e)
		}
	}
	if slices.Contains(eventActors(t, h.m, h.tenant, run.RunRef, "secret_used"), h.luis.Actor()) {
		t.Fatal("a secret_used entry names Luis")
	}
	if resumedBy := eventActors(t, h.m, h.tenant, run.RunRef, "resumed: "); len(resumedBy) != 1 || resumedBy[0] != h.luis.Actor() {
		t.Fatalf("the resume is recorded under %v, want once under Luis (%s), the person who resumed it", resumedBy, h.luis.Actor())
	}

	// Ivan's grant is gone: Luis's next resume keeps no binding, and its entry says so.
	stopAs(h.luis)
	h.grants.set(h.ivan)
	ended, err := h.m.resumeRunAsCaller(ctx, h.tenant, run.RunRef, h.luis.Actor(), h.luis.ActorKind(), "", h.asksOf(h.luis, false))
	if err != nil {
		t.Fatalf("Luis's resume after Ivan's grant ended: %v", err)
	}
	requireNoStandIn(t, "Luis's resume after Ivan's grant ended", h.fr.lastSpec(), "FACTURAS_TOKEN")
	if value, has := specEnvValue(h.fr.lastSpec(), "DEPLOY_TOKEN"); has {
		t.Fatalf("Ivan's session holds DEPLOY_TOKEN = %q after his grant ended", value)
	}
	if len(ended.SecretGrants) != 0 {
		t.Fatalf("after Ivan's grant ended the run names %+v, want no binding", ended.SecretGrants)
	}
	want := "secret_grants_ended FACTURAS_TOKEN<-env/facturas via grant " + facturas.ID + " (no longer granted: the session continues without them)"
	if events := strings.Join(runEventDetails(t, h.m, h.tenant, run.RunRef), "\n"); !strings.Contains(events, want) {
		t.Fatalf("the resume dropped Ivan's binding without saying so:\n%s", events)
	}
}

// A session's granted secrets are its launcher's, whoever resumes it, and a run whose
// launcher cannot be determined delivers none (deny closed). An agent with no account
// behind it starts a session, and Ivan, who is granted env/facturas, resumes it: the
// session holds no stand-in and no binding, and the store is not asked for his secret.
// Ivan's own session resumed by a token that names no account still holds Ivan's secret,
// asked of Ivan's account, and never the token's.
func TestAResumeAsksTheLaunchersGrantsOrNone(t *testing.T) {
	ctx := context.Background()

	t.Run("a run whose launcher cannot be determined", func(t *testing.T) {
		h := newDoorHarness(t, ":memory:")
		h.fr.initSID = "door-no-launcher"
		agent := "agent:door-no-launcher"
		run, err := createProfiledTestRun(t, h.m, ctx, h.tenant, CreateRunParams{
			Transport: TransportStreamJSON, Isolation: IsolationNative, PermissionMode: "default",
			Actor: agent, ActorKind: model.ActorAgent,
		})
		if err != nil {
			t.Fatal(err)
		}
		requireNoStandIn(t, "the agent's launch", h.fr.lastSpec(), "FACTURAS_TOKEN")
		if rec, err := h.m.loadRun(ctx, h.tenant, run.RunRef); err != nil || runLauncher(rec).Stable() {
			t.Fatalf("the run names %+v as its launcher (%v), want no account", runLauncher(rec), err)
		}
		waitFor(t, "conversation id", func() bool { d, _ := h.m.getRun(ctx, h.tenant, run.RunRef); return d.ClaudeSessionID != "" })
		if _, err := h.m.stopRun(ctx, h.tenant, run.RunRef, agent, model.ActorAgent); err != nil {
			t.Fatal(err)
		}
		opened := len(h.watched.openedNames())

		resumed, err := h.m.resumeRunAsCaller(ctx, h.tenant, run.RunRef, h.ivan.Actor(), h.ivan.ActorKind(), "", h.asksOf(h.ivan, false))
		if err != nil {
			t.Fatalf("Ivan's resume of the agent's session: %v", err)
		}
		requireNoStandIn(t, "Ivan's resume of a session whose launcher cannot be determined", h.fr.lastSpec(), "FACTURAS_TOKEN")
		if len(resumed.SecretGrants) != 0 {
			t.Fatalf("the resumed run names %+v, want no binding: its launcher cannot be determined", resumed.SecretGrants)
		}
		if slices.Contains(h.watched.openedNames()[opened:], "env/facturas") {
			t.Fatal("Ivan's resume of the agent's session opened the value of Ivan's secret")
		}
		for _, e := range runEventDetails(t, h.m, h.tenant, run.RunRef) {
			if strings.Contains(e, "env/facturas") {
				t.Fatalf("the run's record names Ivan's secret after his resume of the agent's session: %q", e)
			}
		}
	})

	t.Run("a resume by a token that names no account", func(t *testing.T) {
		h := newDoorHarness(t, ":memory:")
		h.fr.initSID = "door-unnamed-resumer"
		launch := h.launchAs(h.ivan)
		launch.queuedCredential = auth.QueuedCredential{UserID: h.ivan.UserID}
		run, err := createProfiledTestRun(t, h.m, ctx, h.tenant, launch)
		if err != nil {
			t.Fatal(err)
		}
		requireStandIn(t, "Ivan's launch", h.fr.lastSpec(), "FACTURAS_TOKEN")
		waitFor(t, "conversation id", func() bool { d, _ := h.m.getRun(ctx, h.tenant, run.RunRef); return d.ClaudeSessionID != "" })
		if _, err := h.m.stopRun(ctx, h.tenant, run.RunRef, h.ivan.Actor(), h.ivan.ActorKind()); err != nil {
			t.Fatal(err)
		}
		unnamed := auth.Principal{Kind: auth.KindToken, CredID: model.NewID()}
		resumed, err := h.m.resumeRunAsCaller(ctx, h.tenant, run.RunRef, unnamed.Actor(), unnamed.ActorKind(), "", h.asksOf(unnamed, false))
		if err != nil {
			t.Fatalf("the token's resume of Ivan's session: %v", err)
		}
		spec := h.fr.lastSpec()
		requireStandIn(t, "the token's resume of Ivan's session", spec, "FACTURAS_TOKEN")
		if !reflect.DeepEqual(resumed.SecretGrants, facturasDoorBinding("FACTURAS_TOKEN")) {
			t.Fatalf("the resumed run names %+v, want Ivan's binding", resumed.SecretGrants)
		}
		if value, refusal := doorOf(spec).Use(ctx); refusal != "" || string(value) != grantedCanary {
			t.Fatalf("a use in Ivan's session resumed by the token = %q, want Ivan's secret served", refusal)
		}
		if used := eventActors(t, h.m, h.tenant, run.RunRef, "secret_used: secret_used FACTURAS_TOKEN<-env/facturas"); len(used) != 1 || used[0] != h.ivan.Actor() {
			t.Fatalf("the use is recorded under %v, want once under Ivan (%s)", used, h.ivan.Actor())
		}
		for _, e := range runEventDetails(t, h.m, h.tenant, run.RunRef) {
			if strings.Contains(e, "no longer granted") {
				t.Fatalf("the run's record drops Ivan's binding while his grant stands: %q", e)
			}
		}
	})
}

// everyoneGrants grants the same secrets to every person who asks, for the launch paths
// whose caller the test does not make itself.
type everyoneGrants struct {
	mu      sync.Mutex
	secrets []GrantedSecret
}

func (g *everyoneGrants) GrantedTo(_ context.Context, _ model.TenantID, p auth.Principal) ([]GrantedSecret, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if p.UserID.IsZero() {
		return nil, nil
	}
	return slices.Clone(g.secrets), nil
}

// doorVault is a sealed store that holds the granted secret for every tenant.
type doorVault struct{ *fakeVault }

func (v doorVault) Open(ctx context.Context, tenant model.TenantID, locator string) ([]byte, error) {
	if locator == "env/facturas" {
		return []byte(grantedCanary), nil
	}
	return v.fakeVault.Open(ctx, tenant, locator)
}

func facturasLookup(context.Context, string) ([]net.IP, error) { return []net.IP{facturasAddress}, nil }

// requireStandInInLaunches fails unless each child the runner started holds its own
// stand-in and none holds the value.
func requireStandInInLaunches(t *testing.T, path string, runner *fakeRunner, atLeast int) {
	t.Helper()
	runner.mu.Lock()
	specs := slices.Clone(runner.specs)
	runner.mu.Unlock()
	if len(specs) < atLeast {
		t.Fatalf("%s: %d children started, want at least %d", path, len(specs), atLeast)
	}
	seen := map[string]bool{}
	for i, spec := range specs {
		standIn := requireStandIn(t, fmt.Sprintf("%s, child %d", path, i+1), spec, "FACTURAS_TOKEN")
		if seen[standIn] {
			t.Fatalf("%s: two launches hold the same stand-in", path)
		}
		seen[standIn] = true
	}
}

// GUARDRAILS.md check 32, for a granted secret: every way a session's process starts ends
// with either a stand-in the session proxy serves, or the binding kept with one sentence
// that says why not. No path drops the binding unsaid, and none hands the value over.
func TestGrantedSecretOnEveryLaunchPathIsAStandInOrASentence(t *testing.T) {
	ctx := context.Background()

	t.Run("create, a person's resume, the server's resume", func(t *testing.T) {
		h := newDoorHarness(t, ":memory:")
		h.fr.initSID = "door-create"
		run, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
		if err != nil {
			t.Fatal(err)
		}
		first := requireStandIn(t, "create", h.fr.lastSpec(), "FACTURAS_TOKEN")
		waitFor(t, "conversation id", func() bool { d, _ := h.m.getRun(ctx, h.tenant, run.RunRef); return d.ClaudeSessionID != "" })
		stop := func() {
			t.Helper()
			if _, err := h.m.stopRun(ctx, h.tenant, run.RunRef, h.ivan.Actor(), h.ivan.ActorKind()); err != nil {
				t.Fatal(err)
			}
		}
		stop()
		resumed, err := h.m.resumeRunAsCaller(ctx, h.tenant, run.RunRef, h.ivan.Actor(), h.ivan.ActorKind(), "", h.asksOf(h.ivan, false))
		if err != nil {
			t.Fatalf("the person's own resume: %v", err)
		}
		second := requireStandIn(t, "a person's resume", h.fr.lastSpec(), "FACTURAS_TOKEN")
		if second == first {
			t.Fatal("the resumed session holds the stand-in of the launch before it")
		}
		if !reflect.DeepEqual(resumed.SecretGrants, facturasDoorBinding("FACTURAS_TOKEN")) || resumed.SecretGrantNotice != "" {
			t.Fatalf("the resumed run names %+v and says %q, want the binding and no sentence", resumed.SecretGrants, resumed.SecretGrantNotice)
		}
		// The stand-in of the launch before it means nothing to this launch's proxy.
		if door := doorOf(h.fr.lastSpec()); door.StandInSHA256 == sha256.Sum256([]byte(first)) {
			t.Fatal("the resumed session's proxy serves the earlier launch's stand-in")
		}

		// The server's own resume has nobody to ask whether the grant stands: the binding is
		// kept, nothing is delivered and nothing is opened, and the run says so.
		stop()
		before := len(h.watched.openedNames())
		unasked, err := h.m.resumeRun(ctx, h.tenant, run.RunRef, h.ivan.Actor(), h.ivan.ActorKind(), "")
		if err != nil {
			t.Fatalf("the server's own resume: %v", err)
		}
		requireNoStandIn(t, "the server's own resume", h.fr.lastSpec(), "FACTURAS_TOKEN")
		kept := facturasDoorBinding("FACTURAS_TOKEN")
		kept[0].Withheld = secretWithheldNobodyToAsk
		if !reflect.DeepEqual(unasked.SecretGrants, kept) {
			t.Fatalf("after the server's own resume the run names %+v, want the binding kept with its reason: %+v", unasked.SecretGrants, kept)
		}
		if !strings.Contains(unasked.SecretGrantNotice, "env/facturas") || !strings.Contains(unasked.SecretGrantNotice, "nobody to ask") ||
			!strings.Contains(unasked.SecretGrantNotice, "resume it yourself") || strings.Contains(unasked.SecretGrantNotice, ". ") {
			t.Fatalf("the run says %q, want one sentence that says why the secret is not in it and what to do", unasked.SecretGrantNotice)
		}
		if events := strings.Join(runEventDetails(t, h.m, h.tenant, run.RunRef), "\n"); !strings.Contains(events, "(not delivered: resumed with nobody to ask whether the grant stands)") {
			t.Fatalf("the ledger does not say the resume delivered nothing, and why:\n%s", events)
		}
		if opened := h.watched.openedNames()[before:]; slices.Contains(opened, "env/facturas") {
			t.Fatal("a resume with nobody to ask opened the secret's value")
		}

		// The person resumes it: the binding was kept, so the secret is used again.
		stop()
		if _, err := h.m.resumeRunAsCaller(ctx, h.tenant, run.RunRef, h.ivan.Actor(), h.ivan.ActorKind(), "", h.asksOf(h.ivan, false)); err != nil {
			t.Fatal(err)
		}
		requireStandIn(t, "the person's resume after the server's", h.fr.lastSpec(), "FACTURAS_TOKEN")

		// The grant ended while the session was stopped: the resume keeps no binding, and
		// its entry says so.
		stop()
		h.grants.set(h.ivan)
		ended, err := h.m.resumeRunAsCaller(ctx, h.tenant, run.RunRef, h.ivan.Actor(), h.ivan.ActorKind(), "", h.asksOf(h.ivan, false))
		if err != nil {
			t.Fatalf("resuming after the grant ended: %v", err)
		}
		requireNoStandIn(t, "a resume after the grant ended", h.fr.lastSpec(), "FACTURAS_TOKEN")
		if len(ended.SecretGrants) != 0 {
			t.Fatalf("after the grant ended the run names %+v, want no binding", ended.SecretGrants)
		}
		want := "secret_grants_ended FACTURAS_TOKEN<-env/facturas via grant " + facturas.ID + " (no longer granted: the session continues without them)"
		if events := strings.Join(runEventDetails(t, h.m, h.tenant, run.RunRef), "\n"); !strings.Contains(events, want) {
			t.Fatalf("the resume dropped the binding without saying so:\n%s", events)
		}
	})

	t.Run("template", func(t *testing.T) {
		if !templatesHeld {
			t.Skip("session templates are part of Olivares AI Engineer; this build does not carry them")
		}
		h := newDoorHarness(t, ":memory:")
		tpl := seedTemplate(t, h.m, h.tenant, "facturas-renamed", tplBody{Settings: &tplSettings{
			SecretEnv: []SecretEnvRef{{Env: "INVOICES_TOKEN", Secret: "env/facturas"}},
		}})
		p := h.launchAs(h.ivan)
		p.TemplateID = tpl
		dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, p)
		if err != nil {
			t.Fatal(err)
		}
		requireStandIn(t, "template", h.fr.lastSpec(), "INVOICES_TOKEN")
		if _, has := specEnvValue(h.fr.lastSpec(), "FACTURAS_TOKEN"); has {
			t.Fatal("the secret is bound twice: under the template's variable and under its own")
		}
		if !reflect.DeepEqual(dto.SecretGrants, facturasDoorBinding("INVOICES_TOKEN")) {
			t.Fatalf("through the template the run names %+v, want the binding once, under INVOICES_TOKEN", dto.SecretGrants)
		}
	})

	// A session on the vendor's own login whose inference goes through the gateway is held to no
	// host behind the session proxy, so it holds a stand-in.
	t.Run("a session on the vendor's own login through the gateway", func(t *testing.T) {
		h := newGrantHarness(t, ":memory:")
		if _, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan)); err != nil {
			t.Fatal(err)
		}
		requireStandIn(t, "a session on the vendor's own login through the gateway", h.fr.lastSpec(), "FACTURAS_TOKEN")
	})

	// Claude Code's Remote Control, driven through the vendor's relay, is behind the session
	// proxy too: its requests to the secret's address pass through this server.
	t.Run("a Remote Control session", func(t *testing.T) {
		h := newGrantHarness(t, ":memory:")
		p := h.launchAs(h.ivan)
		p.Transport, p.Name = TransportRemoteControl, "remote"
		if _, err := createProfiledTestRun(t, h.m, ctx, h.tenant, p); err != nil {
			t.Fatal(err)
		}
		requireStandIn(t, "a Remote Control session", h.fr.lastSpec(), "FACTURAS_TOKEN")
	})

	// The one local launch the session proxy cannot cover: a container held to no host, which
	// keeps its runtime's own network.
	t.Run("a session with no session proxy", func(t *testing.T) {
		h := newGrantHarness(t, ":memory:")
		dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchUnproxied(h.ivan))
		if err != nil {
			t.Fatal(err)
		}
		requireNoStandIn(t, "a session with no session proxy", h.fr.lastSpec(), "FACTURAS_TOKEN")
		if !reflect.DeepEqual(dto.SecretGrants, facturasBinding("FACTURAS_TOKEN")) || !strings.Contains(dto.SecretGrantNotice, "start a session on a provider your administrators added") {
			t.Fatalf("the run names %+v and says %q, want the binding with its reason and what to use instead", dto.SecretGrants, dto.SecretGrantNotice)
		}
	})

	// A session on another node: this server adds the secret, so that session holds none.
	// The binding is settled where every launch settles it.
	t.Run("a session on another node", func(t *testing.T) {
		h := newDoorHarness(t, ":memory:")
		p := h.launchAs(h.ivan)
		// The launch's profile, resolved as create and resume resolve it.
		p.ProviderProfileRef = ensureRuntimeTestProfileRef(t, h.m, h.tenant)
		if err := h.m.resolveLaunchProfileInto(ctx, h.tenant, &p); err != nil {
			t.Fatal(err)
		}
		p.RunOn = "node-b"
		p.grantedSecretEnv = facturasDoorBinding("FACTURAS_TOKEN")
		before := len(h.watched.openedNames())
		if err := h.m.settleGrantedSecrets(ctx, h.tenant, "run-on-another-node", &p, Credential{bound: BoundProvider{Kind: ProviderKindAnthropic, Endpoint: "https://api.anthropic.com"}}); err != nil {
			t.Fatal(err)
		}
		kept := facturasDoorBinding("FACTURAS_TOKEN")
		kept[0].Withheld = secretWithheldAnotherNode
		if !reflect.DeepEqual(p.grantedSecretEnv, kept) {
			t.Fatalf("on another node the launch keeps %+v, want the binding with its reason: %+v", p.grantedSecretEnv, kept)
		}
		notice := grantedSecretNotice(p.grantedSecretEnv)
		if !strings.Contains(notice, "env/facturas") || !strings.Contains(notice, "another node") || !strings.Contains(notice, "start the session on this server") || strings.Contains(notice, ". ") {
			t.Fatalf("the run says %q, want one sentence that says why and what to do", notice)
		}
		if detail := grantedSecretDetail(p.grantedSecretEnv); !strings.Contains(detail, "(not delivered: the session runs on another node)") {
			t.Fatalf("the ledger's line is %q, want the reason", detail)
		}
		if opened := h.watched.openedNames()[before:]; slices.Contains(opened, "env/facturas") {
			t.Fatal("a launch on another node opened the secret's value")
		}
	})

	// The turn continued after the engine stopped: the next engine resumes the run itself,
	// and asks the launcher it restores.
	t.Run("continue after the engine stops", func(t *testing.T) {
		runner := &fakeRunner{initSID: "door-engine-stop"}
		grants := &everyoneGrants{secrets: []GrantedSecret{facturas}}
		options := []Option{WithSessionWorkspaceRoot(t.TempDir()), WithRunner(runner), WithCredentialSource(staticCred()),
			WithProviderSecretVault(doorVault{newFakeVault()}), WithSessionSecretGrants(grants)}
		m, st, tenant, _ := newRuntimeHarness(t, options...)
		m.UseSecretHostLookup(facturasLookup)
		m.QueuedCredentialCapture = sealCredential
		ref := keyRuntimeTestProfile(t, m, tenant)
		token := auth.QueuedCredential{ID: model.NewID(), UserID: model.NewID(), Kind: auth.KindToken, Version: 1}
		person := auth.Principal{Kind: auth.KindToken, UserID: token.UserID, CredID: token.ID}
		// The launcher holds the profile and tool assignment the next engine checks again
		// before it resumes the run (createRestartableTestRun).
		run, err := createRestartableTestRun(t, m, ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actorU, ActorKind: actorKindU,
			ProviderProfileRef: ref, queuedCredential: token, asks: callerAsks{grantedSecrets: m.askGrantedSecrets(tenant, person)}})
		if err != nil {
			t.Fatal(err)
		}
		requireStandInInLaunches(t, "before the engine stops", runner, 1)
		waitFor(t, "conversation id", func() bool { d, _ := m.getRun(ctx, tenant, run.RunRef); return d.ClaudeSessionID != "" })
		if err := m.Stop(ctx); err != nil {
			t.Fatal(err)
		}
		restarted := restartModule(t, m, st, tenant, options...)
		restarted.UseSecretHostLookup(facturasLookup)
		restarted.QueuedLaunchAuthorization = func(_ context.Context, _ model.TenantID, c auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
			return auth.Principal{Kind: auth.KindToken, UserID: c.UserID, CredID: c.ID}, nil
		}
		if err := restarted.Start(ctx); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the run running again", func() bool {
			d, err := restarted.getRun(ctx, tenant, run.RunRef)
			return err == nil && d.ProcessState == stateRunning
		})
		restarted.rt.approvalWG.Wait()
		requireStandInInLaunches(t, "continue after the engine stops", runner, 2)
	})

	// A launch that waited for a person's approval starts when it is given.
	t.Run("queue", func(t *testing.T) {
		gate := &controlledLaunchApproval{}
		runner := &fakeRunner{initSID: "door-queued"}
		m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(runner), WithCredentialSource(staticCred()), WithLaunchGate(gate),
			WithProviderSecretVault(doorVault{newFakeVault()}), WithSessionSecretGrants(&everyoneGrants{secrets: []GrantedSecret{facturas}}))
		m.UseSecretHostLookup(facturasLookup)
		h := newHarness(t, m)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "door-queued")
		if r := h.doJSON("POST", "/v1/users", admin, map[string]any{"email": "queued-door@fh.invalid", "password": "synthetic-password1", "tenant": tenant.String(), "role": auth.RoleAdmin}, nil); r.code != http.StatusCreated {
			t.Fatalf("tenant admin = %d %s", r.code, r.raw)
		}
		login := h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": "queued-door@fh.invalid", "password": "synthetic-password1"}, nil)
		bearer, _ := login.body["token"].(string)
		issuer := auth.NewAuthenticator(h.st, nil)
		m.QueuedCredentialCapture = issuer.BindQueuedCredential
		m.QueuedLaunchAuthorization = func(ctx context.Context, _ model.TenantID, credential auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
			return issuer.RevalidateQueuedCredential(ctx, credential)
		}
		ref := keyRuntimeTestProfile(t, m, tenant)
		queued := h.doJSON("POST", "/v1/m/sessions/runs", bearer, map[string]any{"provider_profile_ref": ref, "name": "queued door launch"}, tenantHdr(tenant))
		if queued.code != http.StatusAccepted || launchCount(runner) != 0 {
			t.Fatalf("queued = %d %s", queued.code, queued.raw)
		}
		if form := holdsValue(queued.raw, grantedCanary); form != "" || strings.Contains(queued.raw, secretStandInPrefix) {
			t.Fatalf("the answer of a launch that waits carries the value or a stand-in: %s", queued.raw)
		}
		gate.approved.Store(true)
		waitFor(t, "the approved launch to start", func() bool { return launchCount(runner) >= 1 })
		requireStandInInLaunches(t, "queue", runner, 1)
		// A launch body that sets a field only the server writes is answered 400.
		claimed := h.doJSON("POST", "/v1/m/sessions/runs", bearer, map[string]any{"provider_profile_ref": ref, "name": "claims a grant",
			"secret_env": []map[string]any{{"env": "FACTURAS_TOKEN", "secret": "env/facturas", "grant": facturas.ID}}}, tenantHdr(tenant))
		if claimed.code != http.StatusBadRequest || !strings.Contains(claimed.raw, "set by the server") {
			t.Fatalf("a launch body that sets grant = %d %s, want 400 with the sentence", claimed.code, claimed.raw)
		}
	})

	t.Run("fork", func(t *testing.T) {
		checkpointEveryTurn(t) // the fork starts at the first turn's checkpoint
		repo := gitRepoFixture(t)
		fr := &fakeRunner{initSID: "door-fork-source"}
		m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()), WithCheckpointRoot(t.TempDir()),
			WithProviderSecretVault(doorVault{newFakeVault()}), WithSessionSecretGrants(&everyoneGrants{secrets: []GrantedSecret{facturas}}))
		m.UseSecretHostLookup(facturasLookup)
		if err := m.UseSessionWorktrees(t.TempDir(), ""); err != nil {
			t.Fatal(err)
		}
		h := newHarness(t, m)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "door-fork")
		profile := keyRuntimeTestProfile(t, m, tenant)
		wr := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": repo, "name": "repo"}, tenantHdr(tenant))
		ws, _ := wr.body["workspace_ref"].(string)
		if wr.code != http.StatusCreated || ws == "" {
			t.Fatalf("workspace = %d %s", wr.code, wr.raw)
		}
		create := func(extra map[string]any) resp {
			t.Helper()
			body := map[string]any{"provider_profile_ref": profile, "transport": "stream-json", "permission_mode": "default",
				"isolation": "native", "workspace_ref": ws, "worktree": true}
			for k, v := range extra {
				body[k] = v
			}
			return h.doJSON("POST", "/v1/m/sessions/runs", admin, body, tenantHdr(tenant))
		}
		src := create(map[string]any{"name": "source"})
		ref, _ := src.body["run_ref"].(string)
		folder, _ := src.body["workspace_path"].(string)
		if src.code != http.StatusCreated || folder == "" {
			t.Fatalf("source = %d %s", src.code, src.raw)
		}
		proc := fr.lastProc()
		base := "/v1/m/sessions/runs/" + ref
		if r := h.doJSON("POST", base+"/input", admin, map[string]any{"text": "first"}, tenantHdr(tenant)); r.code != http.StatusAccepted {
			t.Fatalf("message = %d %s", r.code, r.raw)
		}
		waitFor(t, "the message reached the child", func() bool { return proc.sentCount() == 1 })
		if err := os.WriteFile(filepath.Join(folder, "a.txt"), []byte("first\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
		waitFor(t, "the turn ended", func() bool {
			q := h.do("GET", base+"/queue", admin, tenantHdr(tenant))
			return q.code == http.StatusOK && q.body["hold"] == nil
		})
		fr.initSID = "door-fork"
		fork := create(map[string]any{"name": "fork", "from_checkpoint": map[string]any{"run": ref, "turn": 1}})
		if fork.code != http.StatusCreated {
			t.Fatalf("fork = %d %s", fork.code, fork.raw)
		}
		requireStandInInLaunches(t, "fork", fr, 2)
		for name, answer := range map[string]resp{"the source": src, "the fork": fork} {
			if form := holdsValue(answer.raw, grantedCanary); form != "" || strings.Contains(answer.raw, secretStandInPrefix) {
				t.Fatalf("the answer of %s carries the value or a stand-in: %s", name, answer.raw)
			}
			if !strings.Contains(answer.raw, `"host":"`+facturas.Host+`"`) {
				t.Fatalf("the answer of %s does not name where the server adds the secret: %s", name, answer.raw)
			}
		}
	})
}

// Regression test: whenever a granted secret is withheld at launch or fails
// upstream TLS verification at runtime, the engine emits structured non-secret warnings and
// records a secret_refused ledger entry without ever leaking the secret value or stand-in.
func TestGrantedSecretWithholdingAndTLSErrorEmitDiagnostics(t *testing.T) {
	ctx := context.Background()
	h := newDoorHarness(t, ":memory:")
	var logs bytes.Buffer
	h.m.log = slog.New(slog.NewTextHandler(&logs, nil))

	baseRef := SecretEnvRef{Env: "FACTURAS_TOKEN", Secret: "env/facturas", Grant: facturas.ID, Host: facturas.Host}

	// 1. Withholding when no caller is available to re-check the grant (nobody_to_ask).
	nobodyRef := baseRef
	nobodyRef.Withheld = secretWithheldNobodyToAsk
	pNobody := &CreateRunParams{
		ProviderHome:     &ProviderHomeSnapshot{Driver: providerDriverClaude},
		grantedSecretEnv: []SecretEnvRef{nobodyRef},
	}
	if err := h.m.settleGrantedSecrets(ctx, h.tenant, "run-diag-nobody", pNobody, Credential{}); err != nil {
		t.Fatalf("nobody_to_ask settle: %v", err)
	}
	if pNobody.secretDoors != nil || pNobody.grantedSecretEnv[0].Withheld != secretWithheldNobodyToAsk {
		t.Fatalf("nobody_to_ask settled to %+v / doors=%v", pNobody.grantedSecretEnv[0], pNobody.secretDoors)
	}
	if !strings.Contains(logs.String(), "reason=nobody_to_ask") || !strings.Contains(logs.String(), "secret=env/facturas") {
		t.Fatalf("nobody_to_ask warning missing from logs: %s", logs.String())
	}
	logs.Reset()

	// 2. Withholding on remote node (another_node).
	pRemote := &CreateRunParams{
		ProviderHome:     &ProviderHomeSnapshot{Driver: providerDriverClaude},
		RunOn:            "remote-node",
		grantedSecretEnv: []SecretEnvRef{baseRef},
	}
	if err := h.m.settleGrantedSecrets(ctx, h.tenant, "run-diag-remote", pRemote, Credential{}); err != nil {
		t.Fatalf("another_node settle: %v", err)
	}
	if pRemote.secretDoors != nil || pRemote.grantedSecretEnv[0].Withheld != secretWithheldAnotherNode {
		t.Fatalf("another_node settled to %+v / doors=%v", pRemote.grantedSecretEnv[0], pRemote.secretDoors)
	}
	if !strings.Contains(logs.String(), "reason=another_node") || !strings.Contains(logs.String(), "secret=env/facturas") {
		t.Fatalf("another_node warning missing from logs: %s", logs.String())
	}
	logs.Reset()

	// 3. Withholding when no session proxy is active (no_session_proxy).
	pNoProxy := &CreateRunParams{
		ProviderHome:     &ProviderHomeSnapshot{Driver: providerDriverClaude},
		Isolation:        IsolationContainer,
		Transport:        TransportRemoteControl,
		grantedSecretEnv: []SecretEnvRef{baseRef},
	}
	if err := h.m.settleGrantedSecrets(ctx, h.tenant, "run-diag-noproxy", pNoProxy, Credential{}); err != nil {
		t.Fatalf("no_session_proxy settle: %v", err)
	}
	if pNoProxy.secretDoors != nil || pNoProxy.grantedSecretEnv[0].Withheld != secretWithheldNoProxy {
		t.Fatalf("no_session_proxy settled to %+v / doors=%v", pNoProxy.grantedSecretEnv[0], pNoProxy.secretDoors)
	}
	if !strings.Contains(logs.String(), "reason=no_session_proxy") || !strings.Contains(logs.String(), "secret=env/facturas") {
		t.Fatalf("no_session_proxy warning missing from logs: %s", logs.String())
	}
	logs.Reset()

	// 4. Withholding on a proxied launch when the secret's address is refused (address).
	badHost := facturas
	badHost.Host = "https://127.0.0.1:8443"
	h.grants.set(h.ivan, badHost)
	if _, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan)); err != nil {
		t.Fatalf("launch with refused address: %v", err)
	}
	requireNoStandIn(t, "refused address", h.fr.lastSpec(), "FACTURAS_TOKEN")
	if !strings.Contains(logs.String(), "reason=address") || !strings.Contains(logs.String(), "secret=env/facturas") {
		t.Fatalf("address refusal warning missing from logs: %s", logs.String())
	}
	logs.Reset()

	// 5. Runtime upstream TLS failure via SecretDoor.OnTLSError emits one structured warning
	// and one secret_refused ledger entry, never leaking secret value or stand-in.
	h.grants.set(h.ivan, facturas)
	dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	spec := h.fr.lastSpec()
	standIn := requireStandIn(t, "tls-diag", spec, "FACTURAS_TOKEN")
	door := doorOf(spec)
	if door == nil || door.OnTLSError == nil {
		t.Fatal("secret door missing OnTLSError diagnostic callback")
	}
	// Trigger twice to verify once-per-(secret,reason) deduplication.
	door.OnTLSError("facturas.example", "unknown certificate authority")
	door.OnTLSError("facturas.example", "unknown certificate authority")

	logged := logs.String()
	if !strings.Contains(logged, "sessions: granted secret withheld from request") || !strings.Contains(logged, "unknown certificate authority") {
		t.Fatalf("TLS error warning missing from logs: %s", logged)
	}
	if form := holdsValue(logged, grantedCanary); form != "" || strings.Contains(logged, standIn) {
		t.Fatalf("logs leaked secret value or stand-in: %s", logged)
	}
	refused := eventsOf(t, h.m, h.tenant, dto.RunRef, "secret_refused")
	if len(refused) != 1 || !strings.Contains(refused[0], "unknown certificate authority") {
		t.Fatalf("secret_refused ledger entries = %v, want 1 entry naming unknown certificate authority", refused)
	}
}
