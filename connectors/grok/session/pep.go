// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

// pep.go is the governed enforcement point for Grok Build hook calls. It owns
// the wire protocol and the deny-closeds; the DECISION belongs to the injected `Decider`, which
// lives on the AGPL side because anchoring needs `/core` and this package CANNOT import it.
//
// The separation is not courtesy: `scripts/check-boundary.sh` breaks the build if a package of
// `connectors/*` reaches `/core` transitively. The compiler upholds the rule, not anyone's
// memory.
//
// ⛔ AND THIS PEP IS NOT CODEX'S WITH ANOTHER NAME, even if its shape is the same. The three
//    differences are exactly the ones a copy-paste would erase, and all three are measured against xAI's
//    public source (same commit pinned in `hook.go`):
//
//    1. **The wire event is snake_case.** `ParseHookPayload` already canonicalizes it, but a PEP
//       that compares against PascalCase literals would not recognize any.
//    2. **There is a second route for the event: the environment.** Grok sets `GROK_HOOK_EVENT` in addition
//       to the body, and a truncated body —the most likely malformation— does not parse. That is why
//       `ParseHookPayload` takes `env`, and why this PEP passes it: without it a cut-off stdin
//       would be denied in the strictest form for not knowing which event it is.
//    3. **The veto is only expressed on `pre_tool_use`.** `Render` knows this and returns
//       `expressed=false` when the agent does not honor the deny of that event. Emitting a 2 that the
//       agent ignores prevents nothing and also leaves in the record the illusion that it did.

// Identity HINT headers that the client stamps from its environment. Grok's payload does not
// carry tenant/agent/organization, so the client sets them. They are HINTS: the principal that
// rules is the bearer that the decider resolves. A hint that contradicts a policy that
// demands firm identity is the decider's problem, not something to take as good here.
const (
	hdrTenant  = "X-Olivares-Grok-Tenant"
	hdrAgent   = "X-Olivares-Grok-Agent"
	hdrOrg     = "X-Olivares-Grok-Org"
	hdrAccount = "X-Olivares-Grok-Account"
)

// Identity is the attribution context of a call.
type Identity struct {
	Tenant  string
	Agent   string
	Org     string
	Account string
}

// Request is the minimal-data view that the governed decider sees. It carries no raw tool arguments:
// only the derived and sanitized reference and the structural fields.
type Request struct {
	Event string
	// ExternalSessionID is Grok's `sessionId`. It is an ALIAS, never our key.
	ExternalSessionID string
	Tool              string
	ResourceRef       string
	// PermissionMode is the posture that the agent ITSELF declares for this call. The source
	// documents its four values —`default`, `auto`, `plan`, `bypassPermissions`—, so it is
	// the agent telling us when it runs without asking permissions. It is REPORTED, never confused with
	// an authorization.
	PermissionMode string
	WorkspaceRoot  string
	Cwd            string
	Identity       Identity
	At             time.Time
	// PayloadDigest is a SHA-256 over the EXACT BYTES that Grok delivered. It is the idempotency
	// discriminator for events that carry no call identifier: two
	// `session_start` of the same session differ in their payload and must not collapse into a single
	// fact, whereas a REDELIVERY is identical byte for byte and must. A server timestamp
	// cannot do this job: a redelivery would have another one and would void the
	// whole guarantee.
	PayloadDigest string
}

// Decision is the governed verdict of a call.
//
// `Enforced` and `Verdict` are SEPARATE fields on purpose: a deny that the event cannot
// express is still a deny for the record —the operator has to see that an attempt was made to
// prevent— and at the same time is NOT enforcement. Collapsing them would force lying in one of the two
// places.
type Decision struct {
	Verdict    Verdict
	Reason     string
	SessionSID string
	Enforced   bool
	// AgentRef is the agent a refusal counts for: the one the caller's credential proved,
	// set only when a written policy refused. It never reaches the wire.
	AgentRef string
}

// DenyClosed builds the default refusal. It is the only way to say no in this
// package: any path that does not reach a governed decision ends here.
func DenyClosed(event, reason string) Decision {
	return Decision{Verdict: VerdictDeny, Reason: reason, Enforced: CanVeto(event)}
}

// Decider is the decision seam. The composition root implements it against the live PDP, the
// session identity plane and the record. `bearer` is the incoming credential: it is opaque here and
// is NOT logged or stored. A nil decider, or any returned error, is a DENY.
type Decider interface {
	Decide(ctx context.Context, req Request, bearer string) (Decision, error)
}

// Observer receives one fact per governed call so that the connector can push it to the bus. It is separate
// from the `Decider` because emitting is the connector's work and deciding is not; keeping them apart is what
// keeps the emission path from growing a second record writer.
type Observer func(req Request, dec Decision)

// PEP is the HTTP surface that the hook client writes to.
type PEP struct {
	decider Decider
	observe Observer
	now     func() time.Time
	env     func(string) string
	maxBody int64
	// onEmitPanic reports a panic that escapes the observer. nil = the loss stays contained
	// and UNREPORTED, which is why the composition root should always set it.
	onEmitPanic func(event string, cause any)
}

// OnEmitPanic registers the sink for an observer panic. It exists so that a swallowed emission
// is at least a RECORDED swallowed emission: a missing observation is a hole in the
// evidence, and a hole nobody counts is the worst.
func (p *PEP) OnEmitPanic(fn func(event string, cause any)) { p.onEmitPanic = fn }

var _ http.Handler = (*PEP)(nil)

// NewPEP builds the point. A nil decider is allowed and denies all calls: a
// VISIBLE deny-closed posture, never a silently open door.
//
// `env` is an INPUT of the contract, not ambient: it is passed explicitly so that the package can be
// tested without polluting the process. nil means «there is no second route for the event».
func NewPEP(d Decider, observe Observer, now func() time.Time, env func(string) string) *PEP {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &PEP{decider: d, observe: observe, now: now, env: env, maxBody: maxHookBody}
}

// ServeHTTP gates a Grok hook call. POST only. What it does not understand is denied in the
// form that event honors — it is never let through, and never denied in a form the event
// ignores, which would amount to the same thing.
func (p *PEP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, p.maxBody))
	if err != nil {
		p.write(w, "", DenyClosed("", "could not read the hook request body (deny-closed)"))
		return
	}
	payload, ok := ParseHookPayload(body, p.env)
	if !ok {
		p.write(w, payload.HookEventName,
			DenyClosed(payload.HookEventName, "unreadable hook payload (deny-closed)"))
		return
	}
	if !IsKnownEvent(payload.HookEventName) {
		// Not an error: a Grok version that adds an event must not thereby acquire an ungoverned
		// path. The exit code gives the client the second channel.
		p.write(w, payload.HookEventName,
			DenyClosed(payload.HookEventName, "unknown hook event (deny-closed)"))
		return
	}

	req := p.requestFrom(payload, r, body)

	if p.decider == nil {
		p.write(w, req.Event, DenyClosed(req.Event, "no governed decider is wired (deny-closed)"))
		return
	}
	dec, derr := p.decider.Decide(r.Context(), req, bearerOf(r))
	if derr != nil {
		p.write(w, req.Event, DenyClosed(req.Event, "governed decision failed (deny-closed)"))
		return
	}
	// A decision that did not resolve a canonical session is not a session fact. The verdict is
	// answered all the same —the agent has to be told— but nothing is emitted: emitting with an
	// empty reference writes a row that the live view drops and that would look like a
	// delivered fact.
	if p.observe != nil && dec.SessionSID != "" {
		p.emit(req, dec)
	}
	p.write(w, req.Event, dec)
}

// emit hands the fact to the observer with a recover around it.
//
// The reason deserves a name: emitting is TELEMETRY and deciding is not. A panic in the observer cannot
// turn an already-made verdict into a 500 — the agent would be left without an answer and, on
// `pre_tool_use`, no verdict is worse than a deny. It is contained, and REPORTED.
func (p *PEP) emit(req Request, dec Decision) {
	defer func() {
		if c := recover(); c != nil && p.onEmitPanic != nil {
			p.onEmitPanic(req.Event, c)
		}
	}()
	p.observe(req, dec)
}

// requestFrom translates the payload into the minimal-data view.
func (p *PEP) requestFrom(pl HookPayload, r *http.Request, body []byte) Request {
	sum := sha256.Sum256(body)
	at := p.now().UTC()
	if pl.Timestamp != "" {
		// The agent's stamp is used IF it parses, and only then. An unreadable timestamp does not
		// silently degrade to «now»: that would tie the fact to the time of receipt, passing it off as
		// the time of origin.
		if t, err := time.Parse(time.RFC3339, pl.Timestamp); err == nil {
			at = t.UTC()
		}
	}
	return Request{
		Event:             pl.HookEventName,
		ExternalSessionID: pl.SessionID,
		Tool:              pl.ToolName,
		ResourceRef:       refFrom(pl),
		PermissionMode:    pl.PermissionMode,
		WorkspaceRoot:     pl.WorkspaceRoot,
		Cwd:               pl.Cwd,
		Identity: Identity{
			Tenant:  strings.TrimSpace(r.Header.Get(hdrTenant)),
			Agent:   strings.TrimSpace(r.Header.Get(hdrAgent)),
			Org:     strings.TrimSpace(r.Header.Get(hdrOrg)),
			Account: strings.TrimSpace(r.Header.Get(hdrAccount)),
		},
		At:            at,
		PayloadDigest: hex.EncodeToString(sum[:]),
	}
}

// refFrom derives the resource reference WITHOUT looking at the input values.
//
// ⛔ Deliberately does NOT read `toolInput`. That is where secrets live —a token in a shell
// argument, a path with a customer's name— and this field travels to a record that is
// audited. What can be asserted without opening it is the scope, and that is enough to govern.
func refFrom(pl HookPayload) string {
	switch {
	case pl.ToolName != "":
		return clipRef(pl.ToolName)
	case pl.WorkspaceRoot != "":
		return clipRef(pl.WorkspaceRoot)
	default:
		return clipRef(pl.Cwd)
	}
}

// maxRefLen bounds a derived reference. A work path can be arbitrarily long and
// this travels to a record that is audited: without a bound, a record entry is set by the caller.
const maxRefLen = 200

// clipRef trims WITHOUT breaking a character.
//
// ⛔ It is NOT `s[:maxRefLen]`, and the difference matters exactly where it costs the most. Cutting by BYTES
//
//	splits a multibyte rune in half and produces INVALID UTF-8 — a path with accents, a
//	customer name in Cyrillic or Japanese— and that result ends up in an audit entry
//	that nobody can later read or compare. Codex's sibling cuts by bytes
//	(`connectors/codex/session/resource.go:120-123`); here it does not, and there is a cell that pins it.
//
//	It is measured in RUNES and not bytes also so that the limit means the same in any
//	language: 200 bytes are 200 characters in English and 66 in Japanese, and a bound that narrows
//	according to the customer's language is a bound that discriminates unintentionally.
func clipRef(s string) string {
	if len(s) <= maxRefLen {
		return s
	}
	runas := []rune(s)
	if len(runas) <= maxRefLen {
		return s
	}
	return string(runas[:maxRefLen]) + "…"
}

// Response is the envelope that travels from the PEP to the hook client.
//
// ⛔⛔ HERE IS THE REAL DIFFERENCE WITH CODEX'S PEP, and a cell of this package found it
//
//	before I did. The temptation is for the PEP to call `Render` and write its stdout, which is
//	what the sibling does. **In Grok that LOSES the verdict.** `Render` is made for the
//	PROCESS —it returns stdout, exit code and whether the deny could be expressed— and its outputs are:
//
//	  allow                        → NIL body, code 0
//	  deny, event WITHOUT veto     → NIL body, code 0, expressed=false
//	  deny on `pre_tool_use`       → {"decision":"deny",...}, code 2
//
//	⇒ A deny on an event without a veto would travel as a **200 with an empty body**, byte for byte
//	identical to an allow. The client could not tell them apart, and the refusal would be lost IN
//	TRANSPORT — not in policy, which is what would make it invisible in any audit.
//
//	That is why the PEP answers the VERDICT and **the client renders**, which is the one that has the
//	agent's stdout and exit code in front of it. Each does its own thing, and neither of the
//	two has to guess the other's.
type Response struct {
	Verdict string `json:"verdict"`
	Reason  string `json:"reason,omitempty"`
	// Expressed says whether a deny can come to PREVENT anything on this event. It is explicit
	// because an inexpressible deny is still a deny for the record and is NOT an
	// enforcement: whoever reads it has to be able to tell which of the two things they are seeing.
	Expressed bool `json:"expressed"`
	// Exit is the code that the client must return to the agent. It is computed here, next to the
	// verdict, so that there are not two tables of the same mapping.
	Exit int `json:"exit"`
	// Event travels back because the client may have arrived here WITHOUT knowing it: a
	// truncated body is recovered through the environment inside the PEP.
	Event string `json:"event"`
}

// write answers the verdict. Always 200: the result of the POLICY is not the result of the
// TRANSPORT, and a deny returned as an HTTP error would be confused with a downed PEP — which is
// precisely the situation in which the client must fail closed on its own.
func (p *PEP) write(w http.ResponseWriter, event string, dec Decision) {
	_, code, expressed := Render(event, dec.Verdict, dec.Reason)
	resp := Response{
		Verdict:   verdictName(dec.Verdict),
		Reason:    dec.Reason,
		Expressed: expressed,
		Exit:      code,
		Event:     event,
	}
	// The rendered body is produced by the CLIENT from this envelope; it is not forwarded, so
	// that there are not two sources of the same truth.
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

func verdictName(v Verdict) string {
	if v == VerdictDeny {
		return "deny"
	}
	return "allow"
}

// bearerOf extracts the bearer. It returns "" when there is none with the expected form, and "" is a
// deny for any decider that requires identity.
func bearerOf(r *http.Request) string {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	const p = "Bearer "
	if len(h) > len(p) && strings.EqualFold(h[:len(p)], p) {
		return strings.TrimSpace(h[len(p):])
	}
	return ""
}
