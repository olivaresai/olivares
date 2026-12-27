// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/grok/session"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// The sibling's doubles are reused —`recordingResolver`, `codexAuthenticator`— because they are
// in this same package and because a second double of the same port is a second truth that
// drifts. What is NOT reused is the store: as there, it is a REAL SQLite. Assertions
// about what the record does with a repeated claim cannot be proven by a mock that
// returns whatever we tell it.

type grokFixture struct {
	tenant model.TenantID
	dec    *grokHookDecider
	res    *recordingResolver
}

func newGrokFixture(t *testing.T) *grokFixture {
	t.Helper()
	ctx := context.Background()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate audit signing key: %v", err)
	}
	signer, err := audit.NewSigner(priv)
	if err != nil {
		t.Fatalf("build audit signer: %v", err)
	}
	st, err := coreengine.Open(ctx, store.Config{
		Engine: store.EngineSQLite, DSN: ":memory:", SignEvent: signer.SignEvent,
	}, nil)
	if err != nil {
		t.Fatalf("open signed store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenant model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		org, err := sys.CreateOrg(ctx, model.Org{Name: "grok-hook", Slug: "grok-hook", Status: model.StatusActive})
		if err == nil {
			tenant = org.TenantID
		}
		return err
	}); err != nil {
		t.Fatalf("provision tenant: %v", err)
	}

	res := &recordingResolver{}
	dec := &grokHookDecider{
		tenant:   tenant,
		authr:    codexAuthenticator{principal: auth.ScopedPrincipal(model.NewID(), "grok-agent", tenant, auth.RoleEditor)},
		sessions: res,
		store:    st,
		clock:    func() time.Time { return time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC) },
		log:      discardLog(),
	}
	return &grokFixture{tenant: tenant, dec: dec, res: res}
}

func grokRequest() session.Request {
	return session.Request{
		Event:             session.EventPreToolUse,
		ExternalSessionID: "grok-session-1",
		Tool:              "Bash",
		ResourceRef:       "Bash",
		PermissionMode:    "bypassPermissions",
		At:                time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC),
		PayloadDigest:     "digest-of-this-call",
	}
}

// ⛔ WITHOUT AN AUTHENTICATED PRINCIPAL IT DENIES. The way to skip authorization cannot be to
// send NOTHING: no hint, no bearer, and the governed call under this point's tenant as
// if it belonged here.
func TestGrokWithoutPrincipalIsDenied(t *testing.T) {
	t.Parallel()

	f := newGrokFixture(t)
	f.dec.authr = nil
	dec, err := f.dec.Decide(context.Background(), grokRequest(), "")
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if dec.Verdict != session.VerdictDeny {
		t.Fatal("without a principal the call has to be denied")
	}
	if f.res.calls != 0 {
		t.Fatal("the identity plane cannot be touched before authorizing")
	}
}

// A tenant hint can only CONFIRM the one this point governs, never select it.
func TestGrokTenantHintCannotRedirect(t *testing.T) {
	t.Parallel()

	f := newGrokFixture(t)
	req := grokRequest()
	req.Identity.Tenant = model.NewID().String()
	dec, err := f.dec.Decide(context.Background(), req, "token")
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if dec.Verdict != session.VerdictDeny {
		t.Fatalf("a hint that is not this point's has to deny: %+v", dec)
	}
	// And an ABSENT hint is legitimate: it confirms nothing and redirects nothing.
	withoutHint, err := f.dec.Decide(context.Background(), grokRequest(), "token")
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if withoutHint.Verdict != session.VerdictAllow {
		t.Fatalf("without a hint and with a member principal it is allowed: %+v", withoutHint)
	}
}

// ⛔ THE PROVIDER NEVER COMES FROM THE PAYLOAD. A provider the caller chooses is a provider
// the caller can impersonate, and the whole no-collision guarantee rests on it being part
// of the alias key.
func TestGrokProviderNeverComesFromThePayload(t *testing.T) {
	t.Parallel()

	f := newGrokFixture(t)
	if _, err := f.dec.Decide(context.Background(), grokRequest(), "token"); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if f.res.calls != 1 {
		t.Fatalf("the identity plane had to be consulted once, %d", f.res.calls)
	}
	var seen string
	for k := range f.res.minted {
		seen = k
	}
	if !strings.HasPrefix(seen, sdkmodel.EngineGrok+":") {
		t.Fatalf("the alias has to go under the grok provider, was %q", seen)
	}
}

// An identity failure is NOT a license to carry on: without a sid the call cannot be attributed,
// recorded or audited afterwards.
func TestGrokIdentityFailureDenies(t *testing.T) {
	t.Parallel()

	f := newGrokFixture(t)
	f.res.err = errors.New("the identity plane is not responding")
	dec, err := f.dec.Decide(context.Background(), grokRequest(), "token")
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if dec.Verdict != session.VerdictDeny {
		t.Fatal("without a resolved identity it is denied")
	}
	if dec.SessionSID != "" {
		t.Fatalf("a session cannot be invented: %q", dec.SessionSID)
	}
}

// ⛔⛔ AN ALLOW THAT COULD NOT BE ANCHORED IS DOWNGRADED TO DENY. It is the rule that makes evidence not
// optional: if the record cannot pick up that we allowed something, we do not allow it.
func TestGrokAllowWithoutReceiptIsDowngraded(t *testing.T) {
	t.Parallel()

	f := newGrokFixture(t)
	f.dec.store = nil // the record is not wired
	dec, err := f.dec.Decide(context.Background(), grokRequest(), "token")
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if dec.Verdict != session.VerdictDeny {
		t.Fatalf("an allow without a receipt has to be downgraded: %+v", dec)
	}
	if !strings.Contains(dec.Reason, "evidence unavailable") {
		t.Fatalf("and it has to say why: %q", dec.Reason)
	}
	// The sid IS KEPT: the session exists even if the record faltered, and losing it would leave the
	// fact with nowhere to hang.
	if dec.SessionSID == "" {
		t.Fatal("downgrading cannot lose the session")
	}
}

// ⛔ AND THE OPPOSITE DIRECTION, which is the one done wrong: a DENY without a receipt STANDS. Losing
// the evidence is serious, but weakening the verdict because the record faltered would be backwards.
func TestGrokDenyWithoutReceiptStands(t *testing.T) {
	t.Parallel()

	f := newGrokFixture(t)
	f.dec.store = nil
	f.dec.eval = denyingEvaluator{}
	dec, err := f.dec.Decide(context.Background(), grokRequest(), "token")
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if dec.Verdict != session.VerdictDeny {
		t.Fatal("a deny stands")
	}
	if strings.Contains(dec.Reason, "evidence unavailable") {
		t.Fatalf("a POLICY deny cannot be rewritten as an evidence failure: %q", dec.Reason)
	}
	if !strings.Contains(dec.Reason, "policy forbids it") {
		t.Fatalf("the policy reason has to survive: %q", dec.Reason)
	}
}

type denyingEvaluator struct{}

func (denyingEvaluator) Evaluate(context.Context, auth.Request) (auth.Decision, error) {
	return auth.Decision{Allow: false, Reason: "policy forbids it"}, nil
}

// ⛔ THE RECORD'S ACTION IS GROK'S, NEVER CODEX'S NOR CLAUDE'S. If two engines wrote
// the same action, their decisions would be indistinguishable to whoever audits.
func TestGrokLedgerActionIsItsOwn(t *testing.T) {
	t.Parallel()

	if got := engineLedgerAction(grokProfile, "allow", "deny"); got != "grok.hook.allow" {
		t.Fatalf("action = %q, want grok.hook.allow", got)
	}
	if grokProfile.ActionRoot == codexProfile.ActionRoot {
		t.Fatal("the two engines share an action root")
	}
	for name, a := range map[string]string{
		"operation": grokProfile.OperationDomain,
		"effect":    grokProfile.EffectDomain,
		"decision":  grokProfile.DecisionDomain,
	} {
		for other, b := range map[string]string{
			"operation": codexProfile.OperationDomain,
			"effect":    codexProfile.EffectDomain,
			"decision":  codexProfile.DecisionDomain,
		} {
			if a == b {
				t.Fatalf("the %s domain of grok is the same as the %s domain of codex: %q", name, other, a)
			}
		}
	}
}

// ⛔ THE PDP VERB IS NOT GUESSED. Grok does not declare whether a tool reads or writes; deriving it
// from the name would turn a guess into the subject of a policy decision — a rule
// written against «:read» would believe it was gating reads and would be gating what our guesser called that.
func TestGrokPdpVerbIsNotGuessed(t *testing.T) {
	t.Parallel()

	f := newGrokFixture(t)
	spy := &spyEvaluator{}
	f.dec.eval = spy
	if _, err := f.dec.Decide(context.Background(), grokRequest(), "token"); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if spy.seen != "grok.tool.use:use" {
		t.Fatalf("permission = %q, want grok.tool.use:use", spy.seen)
	}
	if strings.Contains(spy.seen, ":read") || strings.Contains(spy.seen, ":write") {
		t.Fatal("the verb came out guessed from the mode, which Grok does not declare")
	}
}

type spyEvaluator struct{ seen string }

func (e *spyEvaluator) Evaluate(_ context.Context, r auth.Request) (auth.Decision, error) {
	e.seen = string(r.Permission)
	return auth.Decision{Allow: true}, nil
}

// As Codex's (TestACodexRefusalNamesTheAgentOnlyWhenAPolicyMadeIt).
func TestAGrokRefusalNamesTheAgentOnlyWhenAPolicyMadeIt(t *testing.T) {
	for name, tc := range hookPolicyAnswers {
		t.Run(name, func(t *testing.T) {
			f := newGrokFixture(t)
			f.dec.authr = codexAuthenticator{principal: auth.ScopedPrincipal(model.NewID(), "agent token", f.tenant, auth.RoleEditor).WithAgentIdentity("agent-a")}
			f.dec.eval = hookSecretEvaluator(func(context.Context, auth.Request) (auth.Decision, error) { return tc.answer, tc.err })
			req := grokRequest()
			dec, err := f.dec.Decide(t.Context(), req, "bearer")
			if err != nil || dec.Verdict != session.VerdictDeny {
				t.Fatalf("decided %+v, err=%v; want a refusal", dec, err)
			}
			if finding, ok := session.DenyFinding(req, dec); !ok || finding.AgentRef != tc.agent || finding.SessionRef != "" {
				t.Fatalf("finding = %+v, %v; want agent %q and no session", finding, ok, tc.agent)
			}
		})
	}
}
