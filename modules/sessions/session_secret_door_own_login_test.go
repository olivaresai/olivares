// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// COURSE.md journey 9, Engineer step 3, as the release candidate repeats it: «in a session whose
// tool signed in with a vendor's own login: the result must be the same». A person who is not
// an administrator starts a session on the tool's own sign-in (the runtime test profile:
// Claude Code, no provider record, on an engine whose gateway does not carry its inference, so
// the session is held to its vendor's hosts behind its session proxy), and the secret they were
// granted reaches it as it reaches a session on a provider the administrators added: through
// the session proxy. The child holds
// a stand-in in the secret's variable, the proxy's entry answers the stored value at each use,
// and nothing the engine stored, answered, showed or gave the child carries the value, in any
// form the search knows (scripts/secret-search reads what keepForSecretSearch writes).
func TestGrantedSecretReachesASessionOnTheVendorsOwnLogin(t *testing.T) {
	ctx := context.Background()
	dsn := ":memory:"
	if dir := os.Getenv("OLIVARES_SECRET_SEARCH_DIR"); dir != "" {
		dsn = filepath.Join(dir, "engine-own-login.db")
	}
	h := newGrantHarnessWith(t, dsn)

	dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
	if err != nil {
		t.Fatalf("a launch on the vendor's own login by the person the secret was granted to: %v", err)
	}
	spec := h.fr.lastSpec()
	standIn := requireStandIn(t, "a session on the vendor's own login", spec, "FACTURAS_TOKEN")
	if len(dto.SecretEnv) != 0 || !reflect.DeepEqual(dto.SecretGrants, facturasDoorBinding("FACTURAS_TOKEN")) || dto.SecretGrantNotice != "" {
		t.Fatalf("the run names secret_env %+v, secret_grants %+v and says %q; want the grant's binding with its address, and no sentence",
			dto.SecretEnv, dto.SecretGrants, dto.SecretGrantNotice)
	}

	// The broker path: the proxy's entry answers the value the store holds now.
	door := doorOf(spec)
	for i := 0; i < 2; i++ {
		value, refusal := door.Use(ctx)
		if refusal != "" || string(value) != grantedCanary {
			t.Fatalf("use %d answers a value of %d bytes and %q, want the stored value", i+1, len(value), refusal)
		}
	}

	// The agent prints its environment and a service repeats the credential: the stored output
	// shows the secret's name in place of either.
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

	// Everything the engine stored, answered or gave the child, searched for every form.
	rec, err := h.m.loadRun(ctx, h.tenant, dto.RunRef)
	if err != nil {
		t.Fatal(err)
	}
	stored := map[string]any{"run": dto, "row": rec, "events": runEventDetails(t, h.m, h.tenant, dto.RunRef), "shown": shown(),
		"launched": map[string]any{"program": spec.Program, "dir": spec.Dir, "args": spec.Args, "env": spec.Env}}
	raw, _ := json.Marshal(stored)
	if form := holdsValue(string(raw), grantedCanary); form != "" {
		t.Fatalf("what the engine stored, answered, showed or gave the child carries the value (as %s)", form)
	}
	delete(stored, "launched")
	raw, _ = json.Marshal(stored)
	if strings.Contains(string(raw), standIn) {
		t.Fatal("what the engine stored, answered or showed carries the stand-in")
	}
	keepForSecretSearch(t, "granted-secret-own-login", stored)

	// A colleague who was granted nothing starts a session on the same sign-in: it holds no
	// binding and no stand-in. Its network is the own login's (launchNetworkPolicy), granted
	// secret or not.
	colleague, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.luis))
	if err != nil {
		t.Fatalf("a launch on the vendor's own login by a person who was granted nothing: %v", err)
	}
	requireNoStandIn(t, "a session of a person who was granted nothing", h.fr.lastSpec(), "FACTURAS_TOKEN")
	if len(colleague.SecretGrants) != 0 {
		t.Fatalf("a session with no granted secret names the bindings %+v, want none", colleague.SecretGrants)
	}
}

// A session on the vendor's own login whose inference goes through the gateway is held to no
// host behind the session proxy, a secret granted or not: the organization's network
// from a namespace of its own, never this server's own loopback, with the gateway its one
// declared endpoint (the harness's is http, a provider the proxy carries; an https one is a
// tunnel) and the granted secret its one door. It no longer keeps this server's network behind a
// pass-through proxy.
func TestAnOwnLoginGatewaySessionIsHeldToNoHostBehindTheSessionProxy(t *testing.T) {
	ctx := context.Background()
	h := newGrantHarness(t, ":memory:")
	if _, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan)); err != nil {
		t.Fatalf("Ivan's launch: %v", err)
	}
	gateway := []string{"http://127.0.0.1:9/"}
	np := h.fr.lastSpec().NetworkPolicy
	if np == nil {
		t.Fatal("Ivan's session keeps this server's network (no boundary)")
	}
	if !np.Open || np.PassThrough || !slices.Equal(np.Providers, gateway) || len(np.PublicProviders)+len(np.Granted)+len(np.Tunnels) != 0 ||
		len(np.Secrets) != 1 || np.Secrets[0].Name != "env/facturas" {
		t.Fatalf("Ivan's session's policy: open %t, pass-through %t, providers %v, %d listed, %d granted, %d tunnels, %d secrets; want held to no host, the gateway its one provider and the one granted secret",
			np.Open, np.PassThrough, np.Providers, len(np.PublicProviders), len(np.Granted), len(np.Tunnels), len(np.Secrets))
	}
	if _, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.luis)); err != nil {
		t.Fatalf("Luis's launch: %v", err)
	}
	np = h.fr.lastSpec().NetworkPolicy
	if np == nil || !np.Open || np.PassThrough || !slices.Equal(np.Providers, gateway) || len(np.Secrets) != 0 {
		t.Fatalf("Luis, granted nothing, launches with %+v; want the same policy held to no host, with no secret", np)
	}
}
