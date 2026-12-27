// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// SECRETS GRANTED TO A PERSON, AND THE SESSIONS THAT PERSON STARTS.
//
// An administrator grants a secret that agents use to a person, a group or a department
// (modules/governance session_secrets.go). A value the server holds for a grant never
// enters a session: no child's environment holds it, in any form. The server adds it at
// the secret's declared HTTPS address, for a session whose requests pass through it
// (session_secret_door.go).
//
// What a launch does with a grant on its launcher: it keeps one binding for it, the
// variable and the secret with the grant's id and the address, on the run row and in the
// ledger. A session behind the session proxy holds a stand-in in the variable; any other
// keeps the binding with the reason it delivers nothing, and the run says it in one
// sentence. The binding is not one of the launch's secret_env names: nothing that hands a
// value to a session reads it.
//
// Every launch and every resume asks again. A grant removed since leaves the resumed
// session without the binding, which its ledger entry says, and stops the sessions that
// hold one (StopForRevokedSecret). A resume with nobody to ask keeps the binding and
// delivers nothing.

// GrantedSecret is a secret that agents use which a grant gives a launcher now.
type GrantedSecret struct {
	// ID is the grant's anchor: the id the secret's routes and the record name it by.
	ID string
	// Secret is the env/ entry of the organization's sealed store.
	Secret string
	// Env is the variable the secret declares.
	Env string
	// Host is the one HTTPS address the secret declares, https://host[:port]: where the
	// server adds it to a session's requests.
	Host string
}

// SessionSecretGrants answers which secrets a grant gives a person. The composition root
// wires the governance module and the server's authorizer behind it; nil gives nobody one,
// and an error refuses the launch.
type SessionSecretGrants interface {
	GrantedTo(ctx context.Context, tenant model.TenantID, launcher auth.Principal) ([]GrantedSecret, error)
}

// SessionSecretGrantsOfAccount is the question a resume asks when its caller is not the
// session's launcher: what the launcher's account is granted now, as the server knows that
// account (its roles, its groups, its standing), with no sign-in of the launcher to start
// from. An account that is absent, disabled or suspended is granted nothing. A grants port
// that does not answer it leaves such a resume with nobody to ask.
type SessionSecretGrantsOfAccount interface {
	GrantedToAccount(ctx context.Context, tenant model.TenantID, user model.ID) ([]GrantedSecret, error)
}

// SecretBelowEdition is a secret a stored grant names a launcher for and the running edition
// does not give: Edition is the least edition that does (license.EditionEngineer or higher).
type SecretBelowEdition struct {
	GrantedSecret
	Edition string
}

// SessionSecretGrantsBelowEdition is the question behind one sentence of a run: which secrets
// the account was granted while a license was active, or under a higher edition, and is not
// given now. A grants port that does not answer it leaves that sentence out.
type SessionSecretGrantsBelowEdition interface {
	GrantedBelowEdition(ctx context.Context, tenant model.TenantID, user model.ID) ([]SecretBelowEdition, error)
}

// WithSessionSecretGrants wires the grants on secrets that agents use.
func WithSessionSecretGrants(g SessionSecretGrants) Option {
	return func(m *Module) {
		if g != nil {
			m.rt.SecretGrants = g
		}
	}
}

// askGrantedSecrets is the question a launch of p asks: what p was granted, now. It is kept
// with the live run, so the same question is asked again when a grant is removed. nil when
// no grants are wired.
func (m *Module) askGrantedSecrets(tenant model.TenantID, p auth.Principal) func(context.Context) ([]GrantedSecret, error) {
	if m.rt.SecretGrants == nil {
		return nil
	}
	return func(ctx context.Context) ([]GrantedSecret, error) {
		return m.rt.SecretGrants.GrantedTo(ctx, tenant, p)
	}
}

// askSecretsBelowEdition is the question a launch of the person p asks beside
// askGrantedSecrets: what p was granted and this edition does not give. Its answer is said,
// never handed over, so one that cannot be read is a line in the server's log and refuses no
// launch. A session an agent starts for itself is given nothing, so it is told nothing.
func (m *Module) askSecretsBelowEdition(tenant model.TenantID, p auth.Principal) func(context.Context) []SecretBelowEdition {
	grants, ok := m.rt.SecretGrants.(SessionSecretGrantsBelowEdition)
	if !ok || p.UserID.IsZero() || p.AgentIdentity != "" || p.SessionIdentity != "" {
		return nil
	}
	user := p.UserID
	return func(ctx context.Context) []SecretBelowEdition {
		below, err := grants.GrantedBelowEdition(ctx, tenant, user)
		if err != nil {
			m.warnf("sessions: the granted secrets this edition does not give could not be read; the session starts and does not name them", "err", redactErr(err))
			return nil
		}
		return below
	}
}

// launcherGrants makes the grant question of a resume the launcher's, whoever resumes it:
// a session's granted secrets are those of the person who started it. Only a
// caller who is provably the launcher's own account keeps their own question. Anyone else,
// another person or a caller that names no account, gets the question of the launcher's
// account as the server knows it now, and each use of the secret asks it again. A run whose
// launcher cannot be determined (no account stamped or in its claim holder: an agent's, or
// a row from before the stamp under a token) delivers no granted secret, whoever resumes
// it: nobody is asked, the row's bindings are kept and nothing is delivered. So is a
// resume whose grants port cannot rebuild an account. A resume that asks nobody stays as
// it is.
func (m *Module) launcherGrants(tenant model.TenantID, rec model.Record, asks callerAsks) callerAsks {
	if asks.grantedSecrets == nil {
		return asks
	}
	launcher := runLauncher(rec)
	if launcher.Compare(asks.person) == auth.PersonSame {
		return asks
	}
	asks.grantedSecrets, asks.belowEdition, asks.grantee = nil, nil, ""
	byAccount, ok := m.rt.SecretGrants.(SessionSecretGrantsOfAccount)
	if !ok || !launcher.Stable() {
		return asks
	}
	user := model.ID(launcher.User)
	asks.grantedSecrets = func(ctx context.Context) ([]GrantedSecret, error) {
		return byAccount.GrantedToAccount(ctx, tenant, user)
	}
	person := auth.Principal{Kind: auth.KindUser, UserID: user}
	asks.belowEdition = m.askSecretsBelowEdition(tenant, person)
	asks.grantee = person.Actor()
	return asks
}

// askAttachesSecrets is whether p may give secrets to a session as an administrator, asked
// as a probe: it tells an administrator's own attach from a binding kept for a grant, which
// is not a decision about the request, so it leaves no authorization record (a person whose
// template names a secret they were granted is not a refused administrator).
func (m *Module) askAttachesSecrets(ctx context.Context, tenant model.TenantID, p auth.Principal) func() bool {
	return func() bool {
		return m.principalMayUseSecretEnv(auth.WithAuthorizationRecording(ctx, nil), tenant, p)
	}
}

// errGrantsUnreadable refuses a launch whose launcher's grants could not be read: the run
// would say nothing of a secret its launcher was granted, or keep one that was taken away,
// and neither is said to anybody.
func errGrantsUnreadable(err error) error {
	return errors.Join(&runErr{http.StatusServiceUnavailable,
		"the server could not read which secrets were granted to you, so the session did not start. Start it again; if this repeats, tell your administrator"}, err)
}

// attachesSecrets reports whether the launcher gives secrets to a session as an
// administrator: the 0.9 attach at launch, which a grant never replaces.
func (p *CreateRunParams) attachesSecrets() bool {
	return p.MayUseSecretEnv || (p.asks.attachesSecrets != nil && p.asks.attachesSecrets())
}

// bindGrantedSecrets settles the bindings this launch keeps for the grants on its
// launcher, after the template and the launch's own names are in place. It hands nothing
// over: SecretEnv, the names whose values a launch opens, only ever loses a name here.
//
//   - A name the launch or its template gives for a secret its launcher was granted is
//     that grant's binding, under the variable the launch named, unless the launcher is an
//     administrator: an administrator's own attach stays an attach, as in 0.9.
//   - A binding the run row kept for a grant stays while the grant still covers the
//     launcher. One the grant no longer covers is dropped and named in endedSecretGrants,
//     for the resume's ledger entry. A name the row kept from an administrator's attach is
//     never turned into a grant's binding: it is asked as it was.
//   - A resume with nobody to ask (the server's own, with no launcher restored) keeps the
//     row's bindings as they are and marks each as one this launch delivers nothing for.
//     It is never dropped unasked.
//   - Every other granted secret is bound under the variable it declares, unless the
//     launch names that variable itself (secret_env or env_allow).
//   - A secret the launcher was granted and this edition does not give (a license that
//     ended) is bound the same way with that reason, so the run says it is missing. It
//     refuses nothing and takes no variable from anything the launch does deliver.
//
// Two granted secrets that declare one variable refuse the launch: nothing says which the
// session should hold. A launch or a template that sets a field only the server writes
// (grant, host, withheld) is refused: the schema publishes env and secret alone.
func (p *CreateRunParams) bindGrantedSecrets(ctx context.Context) error {
	p.endedSecretGrants = nil
	if slices.ContainsFunc(p.SecretEnv, SecretEnvRef.serverSet) {
		return errServerSetSecretField()
	}
	if p.asks.grantedSecrets == nil {
		for i := range p.grantedSecretEnv {
			p.grantedSecretEnv[i].Withheld = secretWithheldNobodyToAsk
		}
		return nil
	}
	granted, err := p.asks.grantedSecrets(ctx)
	if err != nil {
		return errGrantsUnreadable(err)
	}
	// A grant gives a session a secret that agents use, never a vault item. The product's
	// grants hold env/ names only (modules/governance); the rule is asked here as well, before
	// a binding is kept or a value opened, so it holds whatever the grants port answers.
	for _, g := range granted {
		if !sessionSecretName(g.Secret) {
			return badRequest(fmt.Sprintf("%q, which was granted to you, is not a session secret (names begin with %s), so the session did not start. Tell your administrator", g.Secret, secretEnvPrefix))
		}
	}
	sort.Slice(granted, func(i, j int) bool { return granted[i].Secret < granted[j].Secret })
	bySecret := make(map[string]GrantedSecret, len(granted))
	for _, g := range granted {
		bySecret[g.Secret] = g
	}
	var below map[string]SecretBelowEdition
	if p.asks.belowEdition != nil {
		for _, b := range p.asks.belowEdition(ctx) {
			if _, given := bySecret[b.Secret]; given || !sessionSecretName(b.Secret) {
				continue
			}
			if below == nil {
				below = map[string]SecretBelowEdition{}
			}
			below[b.Secret] = b
		}
	}
	var attached, bindings []SecretEnvRef
	named, bound := map[string]bool{}, map[string]bool{}
	keep := func(ref SecretEnvRef, g GrantedSecret) {
		// The grant and the address as they are now; whether this launch delivers the
		// secret is settled once its credential is known (settleGrantedSecrets).
		ref.Grant, ref.Host, ref.Withheld = g.ID, g.Host, ""
		bindings = append(bindings, ref)
		named[ref.Env], bound[ref.Secret] = true, true
	}
	// The row's own grant bindings (a resume): kept only while the grant stands.
	for _, ref := range p.grantedSecretEnv {
		if g, covered := bySecret[ref.Secret]; covered {
			keep(ref, g)
		} else if b, stored := below[ref.Secret]; stored {
			// Kept to say what is missing: its variable stays free for a secret the launch delivers.
			ref.Grant, ref.Host, ref.Withheld = b.ID, b.Host, secretWithheldBelow(b.Edition)
			bindings = append(bindings, ref)
			bound[ref.Secret] = true
		} else {
			p.endedSecretGrants = append(p.endedSecretGrants, ref)
		}
	}
	for _, ref := range p.SecretEnv {
		if g, covered := bySecret[ref.Secret]; covered && !p.resuming && !p.attachesSecrets() {
			keep(ref, g)
			continue
		}
		attached = append(attached, ref)
		named[ref.Env], bound[ref.Secret] = true, true
	}
	for _, name := range p.EnvAllow {
		named[name] = true
	}
	added := map[string]string{}
	for _, g := range granted {
		if bound[g.Secret] || named[g.Env] {
			continue
		}
		if other, clash := added[g.Env]; clash {
			return conflictErr(fmt.Sprintf(
				"two secrets granted to you, %s and %s, both set %s, so the session did not start. Ask an administrator to remove one of the two grants",
				other, g.Secret, g.Env))
		}
		added[g.Env] = g.Secret
		bindings = append(bindings, SecretEnvRef{Env: g.Env, Secret: g.Secret, Grant: g.ID, Host: g.Host})
	}
	for _, name := range slices.Sorted(maps.Keys(below)) {
		if b := below[name]; !bound[name] {
			bindings = append(bindings, SecretEnvRef{Env: b.Env, Secret: b.Secret, Grant: b.ID, Host: b.Host, Withheld: secretWithheldBelow(b.Edition)})
		}
	}
	p.SecretEnv, p.grantedSecretEnv = attached, bindings
	return nil
}

// ungrantedSecretEnv are the names an administrator gave: the ones a launch opens.
func ungrantedSecretEnv(refs []SecretEnvRef) []SecretEnvRef {
	var out []SecretEnvRef
	for _, ref := range refs {
		if ref.Grant == "" {
			out = append(out, ref)
		}
	}
	return out
}

// grantedSecretEnv are the bindings kept for a grant: no value is opened for them.
func grantedSecretEnv(refs []SecretEnvRef) []SecretEnvRef {
	var out []SecretEnvRef
	for _, ref := range refs {
		if ref.Grant != "" {
			out = append(out, ref)
		}
	}
	return out
}

// rowSecretEnv is the run row's record of both: the names an administrator gave, as 0.9
// stores them, then the bindings kept for a grant, each with its grant.
func (p CreateRunParams) rowSecretEnv() []SecretEnvRef {
	if len(p.SecretEnv)+len(p.grantedSecretEnv) == 0 {
		return nil
	}
	return append(append([]SecretEnvRef(nil), p.SecretEnv...), p.grantedSecretEnv...)
}

// secretWithheldWords are the ledger's words for why a binding delivers nothing. A binding
// with no reason and no address was stored before the server could add a secret.
func secretWithheldWords(ref SecretEnvRef) string {
	switch ref.Withheld {
	case secretWithheldNoProxy:
		return "the session's requests do not pass through this server"
	case secretWithheldAnotherNode:
		return "the session runs on another node"
	case secretWithheldNobodyToAsk:
		return "resumed with nobody to ask whether the grant stands"
	case secretWithheldAddress:
		return "its address is one the server never sends a secret to, or does not resolve"
	case secretWithheldEngineer:
		return "the grant is part of Olivares AI Engineer, which this server does not run"
	case secretWithheldBusiness:
		return "the grant is part of Olivares AI Business, which this server does not run"
	}
	return "stored before the server could add a secret"
}

// delivered reports whether the session's proxy serves the binding: it carries the
// address and no reason to withhold it.
func (ref SecretEnvRef) delivered() bool {
	return ref.Grant != "" && ref.Host != "" && ref.Withheld == ""
}

// belowEdition reports whether the binding is withheld because the running edition does not
// give a secret through its grant.
func (ref SecretEnvRef) belowEdition() bool {
	return ref.Withheld == secretWithheldEngineer || ref.Withheld == secretWithheldBusiness
}

// secretWithheldBelow is the reason of a binding whose grant edition is the least to give.
func secretWithheldBelow(edition string) string {
	if license.EditionCovers(edition, license.EditionBusiness) {
		return secretWithheldBusiness
	}
	return secretWithheldEngineer
}

// grantedSecretDetail is the ledger's line for the bindings kept for a grant: the variable,
// the secret and the grant, then where the server adds it or why the launch delivers
// nothing. Never a value, never a stand-in.
func grantedSecretDetail(refs []SecretEnvRef) string {
	if len(refs) == 0 {
		return ""
	}
	parts := make([]string, 0, len(refs))
	for _, ref := range refs {
		part := ref.Env + "<-" + ref.Secret + " via grant " + ref.Grant
		if ref.delivered() {
			part += " (delivered through the server at " + ref.Host + ")"
		} else {
			part += " (not delivered: " + secretWithheldWords(ref) + ")"
		}
		parts = append(parts, part)
	}
	return "secret_grants " + strings.Join(parts, ",")
}

// endedSecretGrantDetail is the ledger's line for the bindings a resume dropped because
// their grant no longer covers the person who resumed: said, never dropped unsaid.
func endedSecretGrantDetail(refs []SecretEnvRef) string {
	if len(refs) == 0 {
		return ""
	}
	parts := make([]string, 0, len(refs))
	for _, ref := range refs {
		parts = append(parts, ref.Env+"<-"+ref.Secret+" via grant "+ref.Grant)
	}
	return "secret_grants_ended " + strings.Join(parts, ",") + " (no longer granted: the session continues without them)"
}

// grantedSecretNotice is what a run says about the secrets its launcher was granted that
// are not available in it: one sentence for each reason, with what to do instead. It reads
// the same to the launcher and to anyone else who may read the run. "" for a run with no
// grant, and for one whose granted secrets the server adds.
func grantedSecretNotice(refs []SecretEnvRef) string {
	byReason := map[string][]string{}
	var order []string
	for _, ref := range refs {
		if ref.Grant == "" || ref.delivered() {
			continue
		}
		if _, seen := byReason[ref.Withheld]; !seen {
			order = append(order, ref.Withheld)
		}
		byReason[ref.Withheld] = append(byReason[ref.Withheld], ref.Secret)
	}
	sentences := make([]string, 0, len(order))
	for _, reason := range order {
		names := "Granted secrets (" + strings.Join(byReason[reason], ", ") + ") are not available in "
		switch reason {
		case secretWithheldNoProxy:
			sentences = append(sentences, names+"this kind of session, whose requests do not pass through this server: to use them, start a session on a provider your administrators added.")
		case secretWithheldAnotherNode:
			sentences = append(sentences, names+"a session on another node, because this server adds them: to use them, start the session on this server.")
		case secretWithheldNobodyToAsk:
			sentences = append(sentences, names+"this session, because the server resumed it with nobody to ask whether the grant still stands: to use them, resume it yourself.")
		case secretWithheldAddress:
			sentences = append(sentences, names+"this session, because their address does not resolve from this server or is one it never sends a secret to: ask an administrator to check the address.")
		case secretWithheldEngineer:
			sentences = append(sentences, names+"this session, because granting them to a person is part of Olivares AI Engineer and this server has no active license for it: to use them, ask an administrator to add the license, then start the session again.")
		case secretWithheldBusiness:
			sentences = append(sentences, names+"this session, because granting them to a group or a department is part of Olivares AI Business and this server has no active license for it: to use them, ask an administrator to grant them to you or to add the license, then start the session again.")
		default:
			sentences = append(sentences, names+"this session as it last started: to use them, resume it.")
		}
	}
	return strings.Join(sentences, " ")
}

// secretHold is what a live run keeps of the bindings it holds for a grant: their secrets,
// and the question that says whether its launcher is still granted each.
type secretHold struct {
	secrets []string
	granted func(context.Context) ([]GrantedSecret, error)
}

func (p CreateRunParams) secretHold() secretHold {
	hold := secretHold{granted: p.asks.grantedSecrets}
	for _, ref := range p.grantedSecretEnv {
		// One this edition does not give was never held: removing its grant stops nothing.
		if !ref.belowEdition() {
			hold.secrets = append(hold.secrets, ref.Secret)
		}
	}
	return hold
}

// lost reports whether the run holds a binding for secret through a grant that no longer
// covers its launcher. A run that cannot ask, or whose question fails, has lost it: nobody
// can say the grant still stands.
func (h secretHold) lost(ctx context.Context, secret string) bool {
	held := false
	for _, name := range h.secrets {
		held = held || name == secret
	}
	if !held {
		return false
	}
	if h.granted == nil {
		return true
	}
	granted, err := h.granted(ctx)
	if err != nil {
		return true
	}
	for _, g := range granted {
		if g.Secret == secret {
			return false
		}
	}
	return true
}

// revokedSecretStop is the ledger's note, and what the person reads, when a session is
// stopped because a secret was taken from its launcher.
func revokedSecretStop(secret string) string {
	return "stopped because " + secret + " is no longer granted to the person who started this session; resume it to continue without that secret"
}

// StopForRevokedSecret stops the sessions of tenant that hold a binding for secret through
// a grant which no longer covers their launcher. The composition root calls it after a
// grant on the secret, or its registration, is removed. It is the stop the duration ceiling
// and the denial budget use, with the sentence that says why, and it returns once every
// such session has been told to stop: the processes end off this path. It answers how many
// were stopped.
func (m *Module) StopForRevokedSecret(ctx context.Context, tenant model.TenantID, secret string) int {
	m.rt.mu.Lock()
	runs := make([]*liveRun, 0, len(m.rt.live))
	for _, lr := range m.rt.live {
		if lr.tenant == tenant {
			runs = append(runs, lr)
		}
	}
	m.rt.mu.Unlock()
	stopped := 0
	for _, lr := range runs {
		if !lr.secretHold.lost(ctx, secret) {
			continue
		}
		stopped++
		m.stopForSecret(lr, secret)
	}
	return stopped
}
