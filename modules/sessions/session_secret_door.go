// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A GRANTED SECRET IS USED THROUGH THE SERVER.
//
// A secret that agents use never enters the session of the person it was granted to. The
// session holds a stand-in in the secret's variable, minted for that launch. The session
// proxy, which runs in the engine, puts the value in its place on a request to the one
// HTTPS address the secret declares (egress.SecretDoor), and each time it asks here:
// whether the grant still covers the person who started the session, whether the secret
// still declares that address, and for the value the store holds now. So a grant that
// expired or was removed stops the next use, and a value IT replaced is used at the next
// request, with nothing to change in the session.
//
// A launch with no session proxy in its path (a tool on its vendor's own sign-in that
// keeps the server's network, a session on another node) holds no stand-in: its binding
// is kept with the reason, and the run says it in one sentence. Nothing falls back to the
// value in an environment.
//
// The first use of each secret by a launch is one entry in the record, with the person,
// the session, the secret, the grant and the address, and so is the first use of each new
// value IT put in its place while the session lives: a use of the replacement is a use the
// record must hold, and a thousand uses of one value are one
// entry, not a thousand. A use that cannot be recorded is refused. No entry, sentence or
// log line carries a value, a stand-in or anything derived from either.

// secretStandInPrefix tells whoever finds a stand-in that it is not a secret.
const secretStandInPrefix = "olivares-secret-"

// secretStandIn is a new random stand-in for one secret in one launch. It is not derived
// from the value and says nothing about it.
func secretStandIn() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return secretStandInPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// Why a launch keeps a grant's binding and delivers nothing (SecretEnvRef.Withheld).
const (
	// secretWithheldNoProxy: the session's requests do not pass through this server.
	secretWithheldNoProxy = "no_session_proxy"
	// secretWithheldAnotherNode: the session runs on another node, and this server adds the secret.
	secretWithheldAnotherNode = "another_node"
	// secretWithheldNobodyToAsk: the server resumed the session with no caller whose grant it could ask.
	secretWithheldNobodyToAsk = "nobody_to_ask"
	// secretWithheldAddress: the secret's address is one the server never sends a secret
	// to, or does not resolve from this server.
	secretWithheldAddress = "address"
	// secretWithheldEngineer and secretWithheldBusiness: the grant is of a shape the running
	// edition does not give a secret through, and that edition is the least that does.
	secretWithheldEngineer = "needs_engineer"
	secretWithheldBusiness = "needs_business"
)

// secretUseTimeout bounds the questions one use asks: the grant and the store.
const secretUseTimeout = 10 * time.Second

// secretHostLookupTimeout bounds the one lookup of a secret's address when a session starts. It has
// time for a second answer, as the lookup of the provider's name has.
const secretHostLookupTimeout = egress.HostLookupTimeout

// secretHostLookupFunc resolves the name in a secret's address to its addresses.
type secretHostLookupFunc func(ctx context.Context, host string) ([]net.IP, error)

// UseSecretHostLookup replaces how the address of a secret is resolved when it is
// registered and when a session starts. nil is the server's own resolver. Only tests call
// it: this package's, and the composition root's wired-engine tests (cmd/olivares), which
// is why it is exported; the product wires no other resolver.
func (m *Module) UseSecretHostLookup(lookup func(ctx context.Context, host string) ([]net.IP, error)) {
	m.rt.secretHostLookup = lookup
}

// secretAddress judges the one HTTPS address a secret declares: why the server never adds
// a secret there, or "", and whether its name resolved. A literal address is its own
// answer. The rule is the one a run's approved destinations follow (egress.GrantRefused):
// not this server, loopback, a link-local address or a cloud metadata service; an address
// on the private network may be one.
func (m *Module) secretAddress(ctx context.Context, address string) (refused string, resolved bool) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return "it is not an HTTPS address", true
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		return "it names this server itself", true
	}
	if ip := net.ParseIP(host); ip != nil {
		return egress.GrantRefused([]net.IP{ip}), true
	}
	lookupCtx, cancel := context.WithTimeout(ctx, secretHostLookupTimeout)
	defer cancel()
	lookup := m.rt.secretHostLookup
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		}
	}
	ips, err := lookup(lookupCtx, host)
	if err != nil || len(ips) == 0 {
		return "", false
	}
	return egress.GrantRefused(ips), true
}

// secretAddressRefusal is the one answer a registration gives for an address the server
// would not add a secret at now. A name that does not exist and a name that is not a place
// a secret may be used at (this server, loopback, a link-local address, a cloud metadata
// service) read the same, so the answer tells the person who typed it what to check and
// nothing about which names exist on the server's network.
const secretAddressRefusal = "it does not resolve from this server to an address a secret may be used at. Check the name: " +
	"the service runs on another host than this server, and an address on your private network is accepted"

// SecretAddressProblem returns secretAddressRefusal when the server would not add a secret
// at address now, or "", for the place where an administrator registers it
// (modules/governance): a person who mistypes the address learns it when they type it, and
// not when someone else starts a session. The session's start judges the address again, on
// the addresses its proxy pins: a name can stop resolving between the two.
func (m *Module) SecretAddressProblem(ctx context.Context, address string) string {
	if refused, resolved := m.secretAddress(ctx, address); refused != "" || !resolved {
		return secretAddressRefusal
	}
	return ""
}

// secretDoor is one granted secret a launch delivers through the session proxy.
type secretDoor struct {
	ref SecretEnvRef // the binding: variable, secret, grant and address
	// standIn is what the session holds in the variable.
	standIn string
	// value is the secret as the store held it when the launch started. It is kept for
	// the list withheld from the output only: the proxy is never handed it.
	value string
}

// secretDoors is what a launch holds for the granted secrets it delivers: one door each,
// and what its proxy asks at every use.
type secretDoors struct {
	m                *Module
	tenant           model.TenantID
	runRef           string
	actor, actorKind string
	// forSession is what each opening of a granted secret names in the record of use: the
	// session and the person whose grant it is (the grant is added per secret).
	forSession auth.SecretUse
	// granted is the question the launch asked: what its launcher is granted, now.
	granted func(context.Context) ([]GrantedSecret, error)
	doors   []secretDoor

	mu sync.Mutex
	// valueKey keys the marks in used: random for this launch, held in memory only and
	// never written, so a mark says nothing about a value outside this process, not even
	// to whoever could guess it.
	valueKey []byte
	// used is, for each secret whose use is in the record, the mark of the value that
	// entry was for (valueMark). A use of another value is recorded again.
	used map[string][sha256.Size]byte
	// told are the refusals in the record.
	told map[string]bool
}

// valueMark tells two values of one secret apart without keeping either: an HMAC under
// the launch's own random key. It is compared and never written or logged.
func (d *secretDoors) valueMark(value []byte) [sha256.Size]byte {
	mac := hmac.New(sha256.New, d.valueKey)
	mac.Write(value)
	var out [sha256.Size]byte
	copy(out[:], mac.Sum(nil))
	return out
}

// env are the variables of the child: each holds a stand-in, never a value.
func (d *secretDoors) env() []EnvVar {
	if d == nil {
		return nil
	}
	out := make([]EnvVar, 0, len(d.doors))
	for _, door := range d.doors {
		out = append(out, EnvVar{Name: door.ref.Env, Value: door.standIn})
	}
	return out
}

// entries are the session proxy's: for each door the digest of its stand-in, its address
// and the question it asks at each use. No value.
func (d *secretDoors) entries() []egress.SecretDoor {
	if d == nil {
		return nil
	}
	out := make([]egress.SecretDoor, 0, len(d.doors))
	for _, door := range d.doors {
		out = append(out, egress.SecretDoor{Name: door.ref.Secret, Address: door.ref.Host,
			StandInSHA256: sha256.Sum256([]byte(door.standIn)), Use: d.use(door),
			OnTLSError: d.tlsError(door)})
	}
	return out
}

// withheld are the names and values the run's output never carries: each stand-in, and
// the value in case the service's answer repeats it.
func (d *secretDoors) withheld() (refs []SecretEnvRef, values []EnvVar) {
	if d == nil {
		return nil, nil
	}
	for _, door := range d.doors {
		refs = append(refs, SecretEnvRef{Env: door.ref.Env, Secret: door.ref.Secret})
		values = append(values, EnvVar{Name: door.ref.Env, Value: door.standIn}, EnvVar{Name: door.ref.Env, Value: door.value})
	}
	return refs, values
}

// headerValueProblem reports whether value cannot travel in a request header: the one
// place the server puts a granted secret.
func headerValueProblem(value []byte) bool {
	return slices.ContainsFunc(value, func(c byte) bool { return c < 0x20 || c == 0x7f })
}

// openGrantedSecret opens the value of a granted secret for one launch, to refuse a
// session whose store cannot open it and to withhold it from the session's output. Each
// refusal says what an administrator does: the person who was granted the secret cannot
// change it. use names the person and the session the record holds the opening for; the
// secret's grant is added here.
func (m *Module) openGrantedSecret(ctx context.Context, tenant model.TenantID, ref SecretEnvRef, use auth.SecretUse) (string, error) {
	if m.rt.ProviderVault == nil {
		return "", &runErr{http.StatusServiceUnavailable, ref.Secret + " was granted to you, and no sealed store is wired on this node to open it, so the session did not start. Tell your administrator"}
	}
	use.Grant = ref.Grant
	value, err := m.rt.ProviderVault.Open(auth.WithSecretUse(ctx, use), tenant, ref.Secret)
	switch {
	case errors.Is(err, auth.ErrSecretNotFound):
		return "", conflictErr(ref.Secret + " was granted to you, and the organization's store holds no value for it, so the session did not start. Ask an administrator to enter it again")
	case err != nil:
		return "", errors.Join(&runErr{http.StatusServiceUnavailable,
			"the organization's store could not open " + ref.Secret + ", which was granted to you, so the session did not start. Tell your administrator"}, err)
	}
	defer clear(value)
	switch {
	case len(value) < minSecretValue:
		return "", conflictErr(fmt.Sprintf("%s, which was granted to you, is shorter than %d characters, too short to withhold from the session output, so the session did not start. Ask an administrator to store a longer value",
			ref.Secret, minSecretValue))
	case headerValueProblem(value):
		return "", conflictErr(ref.Secret + ", which was granted to you, holds a line break or a control character, and the server adds a granted secret to a request header, which cannot carry one, so the session did not start. Ask an administrator to store it on one line")
	}
	return string(value), nil
}

// settleGrantedSecrets decides, for each binding this launch keeps for a grant, whether the
// session's proxy serves it or why not, after the launch's credential is known and before
// its row is written. It is the one place a create, a resume, the turn continued after the
// engine stopped, a fork, a template's launch and a queued launch pass, so each of them
// ends with either a stand-in or the reason on the binding, never with neither.
func (m *Module) settleGrantedSecrets(ctx context.Context, tenant model.TenantID, runRef string, p *CreateRunParams, cred Credential) error {
	p.secretDoors = nil
	if len(p.grantedSecretEnv) == 0 {
		return nil
	}
	driver := launchDriverKey(*p)
	// The session proxy is in the path of exactly the launches childSpec gives a policy.
	proxied := childNetworkPolicy(*p, m.rt.baseURL, driver, cred.bound, launchNetworkModel(driver, *p, childDecision{cred: cred}), nil, nil) != nil
	// The record of a use names the person whose grant it is: the launcher, also when
	// another person resumed the session (the resume's own entry names that person). That
	// is whom the grant question is about (asks.person, or the grantee), not the actor: a
	// launch made with a person's token carries the token as its actor. The department is
	// that person's too (grantedUseDepartment).
	actor, actorKind := p.Actor, p.ActorKind
	person := p.asks.person.User
	if p.asks.grantee != "" {
		actor, actorKind = p.asks.grantee, model.ActorUser
		person = auth.PersonRefFromActor(p.asks.grantee).User
	}
	if person == "" {
		person = auth.PersonRefFromActor(actor).User
	}
	use := auth.SecretUse{Kind: auth.SecretUseSession, Session: runRef}
	use.Person, _ = userAccount("user", person)
	use.Department = m.grantedUseDepartment(ctx, tenant, p, use.Person)
	valueKey := make([]byte, sha256.Size)
	if _, err := rand.Read(valueKey); err != nil {
		return &runErr{http.StatusServiceUnavailable, "the key that tells the values of a granted secret apart in the record of its use could not be made on this node, so the session did not start"}
	}
	doors := &secretDoors{m: m, tenant: tenant, runRef: runRef, actor: actor, actorKind: actorKind, forSession: use,
		granted: p.asks.grantedSecrets, valueKey: valueKey, used: map[string][sha256.Size]byte{}, told: map[string]bool{}}
	for i := range p.grantedSecretEnv {
		ref := &p.grantedSecretEnv[i]
		if ref.Withheld == secretWithheldNobodyToAsk || ref.belowEdition() {
			m.warnf("sessions: granted secret withheld from launch",
				"run_ref", runRef, "secret", ref.Secret, "grant", ref.Grant, "env", ref.Env,
				"host", ref.Host, "reason", ref.Withheld, "detail", secretWithheldWords(*ref))
			continue
		}
		ref.Withheld = ""
		switch {
		case p.RunOn != "":
			ref.Withheld = secretWithheldAnotherNode
			m.warnf("sessions: granted secret withheld from launch",
				"run_ref", runRef, "secret", ref.Secret, "grant", ref.Grant, "env", ref.Env,
				"host", ref.Host, "reason", ref.Withheld, "detail", secretWithheldWords(*ref))
		case !proxied:
			ref.Withheld = secretWithheldNoProxy
			m.warnf("sessions: granted secret withheld from launch",
				"run_ref", runRef, "secret", ref.Secret, "grant", ref.Grant, "env", ref.Env,
				"host", ref.Host, "reason", ref.Withheld, "detail", secretWithheldWords(*ref))
		default:
			if refused, resolved := m.secretAddress(ctx, ref.Host); refused != "" || !resolved {
				ref.Withheld = secretWithheldAddress
				detail := refused
				if !resolved {
					detail = "address did not resolve from this server"
				}
				m.warnf("sessions: granted secret withheld from launch",
					"run_ref", runRef, "secret", ref.Secret, "grant", ref.Grant, "env", ref.Env,
					"host", ref.Host, "reason", ref.Withheld, "detail", detail)
				continue
			}
			value, err := m.openGrantedSecret(ctx, tenant, *ref, use)
			if err != nil {
				return err
			}
			standIn, err := secretStandIn()
			if err != nil {
				return &runErr{http.StatusServiceUnavailable, "a stand-in for " + ref.Secret + " could not be made on this node, so the session did not start"}
			}
			doors.doors = append(doors.doors, secretDoor{ref: *ref, standIn: standIn, value: value})
		}
	}
	if len(doors.doors) == 0 {
		return nil
	}
	if len(doors.doors) > egress.MaxSecretDoors {
		return conflictErr(fmt.Sprintf("more than %d secrets are granted to you, and a session holds at most that many, so the session did not start. Ask an administrator to remove a grant", egress.MaxSecretDoors))
	}
	// A value the output's marks could complete is refused before any child exists, as an
	// attached secret's is (resolveSecretEnv).
	refs, values := doors.withheld()
	if env, collides := markerCollision(append(slices.Clone(p.SecretEnv), refs...), append(slices.Clone(p.secretEnvValues), values...)); collides {
		return conflictErr("the value of a secret this session holds for " + env + " shares text with the mark that replaces a secret in the session output, so it could not be withheld there and the session did not start. Ask an administrator to store a different value")
	}
	if env, collides := cutMarkCollision(values); collides {
		return conflictErr("the value of a secret this session holds for " + env + " shares text with the note that ends a cut line in the session output, so it could not be withheld there and the session did not start. Ask an administrator to store a different value")
	}
	p.secretDoors = doors
	return nil
}

// grantedUseDepartment is the department the record of a granted secret's use names: that
// of the person whose grant it is, the entry's person. A launch, or a resume by that person,
// names the departments of its caller's standing, as an attached secret's use does
// (launchSecretUse). A resume by another person names the launcher's departments as the
// server knows the account now (DepartmentsOfAccount), never those of the person who
// resumed it. Departments that cannot be read leave the department out of the record
// instead of refusing the resume, as launchSecretUse does.
func (m *Module) grantedUseDepartment(ctx context.Context, tenant model.TenantID, p *CreateRunParams, person model.ID) string {
	if p.asks.grantee == "" {
		return p.callerDepartment()
	}
	byAccount, ok := m.rt.Standards.(DepartmentsOfAccount)
	if !ok || person.IsZero() {
		return ""
	}
	departments, err := byAccount.DepartmentsOfAccount(ctx, tenant, person)
	if err != nil {
		m.warnf("sessions: the launcher's departments could not be read; the record of a granted secret's use names none", "err", redactErr(err))
		return ""
	}
	return strings.Join(departments, ",")
}

// secretDoorLaunchRefusal is the last look before a child exists: a launch that holds a
// stand-in starts only with a session proxy that holds its entry, on this server. Anything
// else refuses; it is a guard, as settleGrantedSecrets and childSpec arrange both.
func secretDoorLaunchRefusal(p CreateRunParams, spec LaunchSpec) error {
	if p.secretDoors == nil || len(p.secretDoors.doors) == 0 {
		return nil
	}
	if spec.RunOn != "" || spec.NetworkPolicy == nil || len(spec.NetworkPolicy.Secrets) != len(p.secretDoors.doors) {
		return &runErr{http.StatusServiceUnavailable,
			"the server could not prepare the connection that adds a granted secret to this session's requests, so the session did not start. Start the session again; if this repeats, tell your administrator"}
	}
	return nil
}

// use is what the session proxy asks at every request that carries door's stand-in to its
// address: the value the store holds now, or the one sentence that request is answered
// with. It asks the grant first, so a value is opened only for a person the grant covers.
func (d *secretDoors) use(door secretDoor) func(context.Context) ([]byte, string) {
	secret := door.ref.Secret
	return func(ctx context.Context) ([]byte, string) {
		ctx, cancel := context.WithTimeout(ctx, secretUseTimeout)
		defer cancel()
		if d.granted == nil {
			return nil, d.refuse(door, "nobody to ask", "nobody can say whether "+secret+" is still granted to the person who started this session, so the server did not add it to this request. Resume the session to use it.")
		}
		granted, err := d.granted(ctx)
		if err != nil {
			return nil, d.refuse(door, "the grants could not be read", "the server could not read whether "+secret+" is still granted to the person who started this session, so it did not add it to this request. Try again; if this repeats, tell your administrator.")
		}
		at := slices.IndexFunc(granted, func(g GrantedSecret) bool { return g.Secret == secret })
		if at < 0 {
			return nil, d.refuse(door, "no longer granted", secret+" is no longer granted to the person who started this session, so the server did not add it to this request.")
		}
		if granted[at].Host != door.ref.Host {
			return nil, d.refuse(door, "its address changed", "the address of "+secret+" changed since this session started, so the server did not add it to this request. Resume the session to use it at its new address.")
		}
		if d.m.rt.ProviderVault == nil {
			return nil, d.refuse(door, "no store is wired", "no sealed store is wired on this node to open "+secret+", so the server did not add it to this request. Tell your administrator.")
		}
		opened := d.forSession
		opened.Grant = door.ref.Grant
		value, err := d.m.rt.ProviderVault.Open(auth.WithSecretUse(ctx, opened), d.tenant, secret)
		switch {
		case errors.Is(err, auth.ErrSecretNotFound):
			return nil, d.refuse(door, "the store holds no value", "the organization's store holds no value for "+secret+" now, so the server did not add it to this request. Ask an administrator to enter it again.")
		case err != nil:
			return nil, d.refuse(door, "the store could not open it", "the organization's store could not open "+secret+", so the server did not add it to this request. Tell your administrator.")
		case len(value) == 0 || headerValueProblem(value):
			clear(value)
			return nil, d.refuse(door, "its value cannot travel in a header", "the value of "+secret+" is empty or holds a line break or a control character, which a request header cannot carry, so the server did not add it to this request. Ask an administrator to store it again.")
		}
		if !d.recordUse(door, value) {
			clear(value)
			return nil, "the server could not record this use of " + secret + ", so it did not add it to this request. Try again; if this repeats, tell your administrator."
		}
		return value, ""
	}
}

// secretDoorDetail is the record's line for a door: the variable, the secret, the grant
// and the address. Never a value, never the stand-in.
func secretDoorDetail(ref SecretEnvRef) string {
	return ref.Env + "<-" + ref.Secret + " via grant " + ref.Grant + " at " + ref.Host
}

// secretReplacedNote ends the entry of a use of a value other than the one the last entry
// was for: IT replaced the secret while the session lived. It says that the value changed,
// which the store's own record of the replacement says too, and nothing about either value.
const secretReplacedNote = " (a new value: the secret was replaced since its last recorded use)"

// recordUse writes the entry of this launch's first use of the secret, and of the first
// use of each value that replaced the one last recorded, with the person who started the
// session as its actor, and reports whether the record holds it. A use of the value
// already recorded writes nothing; a use is never served ahead of its entry.
func (d *secretDoors) recordUse(door secretDoor, value []byte) bool {
	mark := d.valueMark(value)
	d.mu.Lock()
	defer d.mu.Unlock()
	last, recorded := d.used[door.ref.Secret]
	if recorded && hmac.Equal(last[:], mark[:]) {
		return true
	}
	detail := "secret_used " + secretDoorDetail(door.ref)
	if recorded {
		detail += secretReplacedNote
	}
	ctx, cancel := context.WithTimeout(context.Background(), secretUseTimeout)
	defer cancel()
	if _, err := d.m.transition(ctx, d.tenant, d.runRef, transitionInput{
		event: "secret_used", detail: detail, keepReason: true,
		actor: d.actor, actorKind: d.actorKind,
	}); err != nil {
		d.m.warnf("sessions: a use of a granted secret could not be recorded; the use is refused",
			"run_ref", d.runRef, "secret", door.ref.Secret, "error", err.Error())
		return false
	}
	d.used[door.ref.Secret] = mark
	return true
}

// tlsError returns the proxy callback that logs and records an untrusted upstream TLS
// certificate at door's registered HTTPS address (never logging secret values or stand-ins).
func (d *secretDoors) tlsError(door secretDoor) func(host, detail string) {
	return func(host, detail string) {
		reason := "upstream TLS certificate not trusted"
		if detail != "" {
			reason += " (" + detail + ")"
		}
		d.refuse(door, reason, "")
	}
}

// refuse records, once for each reason, that a use of the secret was refused, and returns
// the sentence the request is answered with. The refusal stands whether or not the entry
// could be written.
func (d *secretDoors) refuse(door secretDoor, reason, sentence string) string {
	d.mu.Lock()
	first := !d.told[door.ref.Secret+"\x00"+reason]
	d.told[door.ref.Secret+"\x00"+reason] = true
	d.mu.Unlock()
	if !first {
		return sentence
	}
	d.m.warnf("sessions: granted secret withheld from request",
		"run_ref", d.runRef, "secret", door.ref.Secret, "grant", door.ref.Grant,
		"host", door.ref.Host, "reason", reason)
	ctx, cancel := context.WithTimeout(context.Background(), secretUseTimeout)
	defer cancel()
	if _, err := d.m.transition(ctx, d.tenant, d.runRef, transitionInput{
		event: "secret_refused", detail: "secret_refused " + secretDoorDetail(door.ref) + ": " + reason, keepReason: true,
		actor: d.actor, actorKind: d.actorKind,
	}); err != nil {
		d.m.warnf("sessions: a refused use of a granted secret was not recorded", "run_ref", d.runRef, "secret", door.ref.Secret, "error", err.Error())
		d.mu.Lock()
		delete(d.told, door.ref.Secret+"\x00"+reason)
		d.mu.Unlock()
	}
	return sentence
}
