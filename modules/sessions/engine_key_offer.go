// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// THE ENGINE'S OWN ENVIRONMENT KEY, OFFERED AT FIRST RUN (release owner, 2026-11-15).
//
// A session never inherits the engine's environment: toolEnv and the child launch hand
// a tool only its governed values, so an ANTHROPIC_API_KEY the service was started with
// signs nothing in. That stays. What this adds is the one way such a key reaches a
// session: the person asks for it. The engine then copies the key, server-side, into the
// governed secret store as a provider record (CreateProviderRecord: sealed in the vault,
// audited), makes the caller's own account of the tool (CreateOwnProviderAccount) and
// puts that account on the record. The browser names the tool and nothing else; the key
// is never in a request or a response.
//
// Who may: a person signed in as themselves who is a system administrator, or the only
// person on this node. On a server several people use, the key is the operator's, and
// each person signs in with their own account instead (per_person on the read).

// engineKeySource is one tool's key variable in the engine's environment.
type engineKeySource struct {
	driver, variable string
	// baseVariable names the endpoint the key was issued for, when the engine was started
	// for a gateway: the record keeps it, so the key never goes to the vendor's own address.
	baseVariable string
}

// engineKeySources are the tools whose vendor key the engine's environment may hold:
// the two whose server login is offered at first run too.
var engineKeySources = []engineKeySource{
	{providerDriverClaude, "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL"},
	{providerDriverCodex, "OPENAI_API_KEY", "OPENAI_BASE_URL"},
}

func engineKeySourceFor(driver string) (engineKeySource, bool) {
	for _, src := range engineKeySources {
		if src.driver == driver {
			return src, true
		}
	}
	return engineKeySource{}, false
}

// engineKey is the key the engine's environment holds for src, when it is one a provider
// record accepts. Read at the moment it is asked, never kept.
func engineKey(src engineKeySource) (key, baseURL string, err error) {
	facts, _ := driverfacts.Lookup(src.driver)
	key, kerr := validProviderKey(os.Getenv(src.variable))
	if kerr != nil {
		return "", "", &runErr{http.StatusNotFound, "this server's environment holds no key for " + facts.Name}
	}
	// The address the key was issued for travels with it, checked as Providers checks any
	// address; one a record cannot hold, or the tool cannot run on, refuses the key.
	baseURL, berr := validProviderBaseURL(facts.OwnKind, os.Getenv(src.baseVariable))
	if berr != nil || !recordServesDriver(facts.OwnKind, baseURL, "", src.driver) {
		return "", "", conflictErr("this server's environment names an endpoint in " + src.baseVariable +
			" that a provider key cannot be registered for, so its key is not taken; register the key in Providers instead")
	}
	return key, baseURL, nil
}

// mayTakeEngineKey: a person signed in as themselves who is a system administrator with
// no session scope, or the only person on this node; never one placed in a department, who
// administers nothing of the server's.
func (m *Module) mayTakeEngineKey(ctx context.Context, tenant model.TenantID, p auth.Principal) bool {
	if p.Kind != auth.KindUser || p.UserID.IsZero() {
		return false
	}
	if _, confined := p.ConfinedWorkspaceIn(tenant); confined {
		return false
	}
	return (p.Superadmin && p.SessionScope().IsZero()) || m.onePersonServer(ctx)
}

// multiPersonServer reports a node with more than one active person. A count that cannot
// be read, or is not wired, says nothing either way: false.
func (m *Module) multiPersonServer(ctx context.Context) bool {
	if m.ActiveUserCount == nil {
		return false
	}
	n, capped, err := m.ActiveUserCount(ctx, 1)
	return err == nil && (capped || n > 1)
}

// ownAccountTakesKey is the one rule the offer and the adoption share: nil when the caller
// has no own account of driver, or an unused one (on its own login, on no key, not signed
// in); errEngineKeyOwnAccount when theirs is signed in or on a key; a 503 when its sign-in
// cannot be read. Only the tool's status is asked; nothing is made.
func (m *Module) ownAccountTakesKey(ctx context.Context, tenant model.TenantID, p auth.Principal, driver string) error {
	env, err := m.localEnvironment()
	if err != nil {
		return err
	}
	accounts, _, err := m.ListProviderAccounts(ctx, tenant, ProviderAccountFilter{EnvironmentRef: env, Driver: driver},
		model.Query{Filters: []model.Filter{eq(colPPOwnerRef, p.UserID.String())}, Limit: accountNamePageSize})
	if err != nil {
		return err
	}
	for _, a := range accounts {
		if a.State == ProfileRetired {
			continue
		}
		if a.State != ProfileActive || a.AuthSource != AuthSourceAccountHome || a.ProviderRecordRef != "" {
			return errEngineKeyOwnAccount
		}
		if m.ProfileLogin == nil {
			return &runErr{http.StatusServiceUnavailable, "this node cannot tell whether your own account is signed in"}
		}
		if _, signedIn, err := m.ProfileLogin(ctx, tenant, driver, a.Ref); err != nil {
			return &runErr{http.StatusServiceUnavailable, "the sign-in of your own account could not be read"}
		} else if signedIn {
			return errEngineKeyOwnAccount
		}
	}
	// Only a retired one: another cannot be made yet (CreateOwnProviderAccount), so the
	// adoption would refuse, and the key is not offered.
	if len(accounts) > 0 && allRetired(accounts) {
		return errEngineKeyRetiredAccount
	}
	return nil
}

// errEngineKeyRetiredAccount: the caller's own account of the tool was retired, and a
// new one cannot be made yet.
var errEngineKeyRetiredAccount = &runErr{http.StatusConflict, "your own account of this tool was retired and cannot be made again yet"}

func allRetired(accounts []ProviderAccount) bool {
	for _, a := range accounts {
		if a.State != ProfileRetired {
			return false
		}
	}
	return true
}

type engineKeyDTO struct {
	Driver   string `json:"driver"`
	Variable string `json:"variable"`
}

type engineKeysDTO struct {
	Items api.JSONArray[engineKeyDTO] `json:"items"`
	// PerPerson: more than one person uses this server, so each signs in with their own
	// account; the service user's login is not offered to anyone.
	PerPerson bool `json:"per_person"`
}

// engineKeyRoutes mounts the offer under /v1/m/sessions/. Both take the own-account
// permission: what they make is the caller's own account, and nobody else's.
func (m *Module) engineKeyRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/engine-keys", permAccountOwn, m.handleEngineKeys)
	reg.Handle("POST", "/engine-keys/{driver}/adopt", permAccountOwn, m.handleAdoptEngineKey)
	reg.Handle("POST", "/engine-keys/{driver}/release", permAccountOwn, m.handleReleaseEngineKey)
}

// handleEngineKeys names the tools whose key the engine's environment holds and the variable each is in, never the key, to a person who may take one for their own account and has none of that tool yet, and says whether each person on this server signs in with their own account.
func (m *Module) handleEngineKeys(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ctx := r.Context()
	out := engineKeysDTO{Items: api.JSONArray[engineKeyDTO]{}, PerPerson: m.multiPersonServer(ctx)}
	if m.mayTakeEngineKey(ctx, mc.Tenant, mc.Principal) {
		for _, src := range engineKeySources {
			if _, _, err := engineKey(src); err != nil {
				continue
			}
			if err := m.requireNamedTool(ctx, mc, src.driver); errors.Is(err, ErrProfileNotAssigned) {
				continue
			} else if err != nil {
				writeRunErr(w, r, err)
				return
			}
			// Offered exactly when the adoption would accept: an own account it would
			// refuse, or whose sign-in cannot be read, is no offer.
			if m.ownAccountTakesKey(ctx, mc.Tenant, mc.Principal, src.driver) == nil {
				out.Items = append(out.Items, engineKeyDTO{Driver: src.driver, Variable: src.variable})
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// handleAdoptEngineKey copies the key the engine's environment holds for a tool into the provider vault and makes it the caller's own account of that tool, recording the act in the audit log; the request carries no key.
func (m *Module) handleAdoptEngineKey(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ctx := r.Context()
	src, ok := engineKeySourceFor(strings.ToLower(strings.TrimSpace(chi.URLParam(r, "driver"))))
	if !ok {
		writeRunErr(w, r, badRequest("the server's environment can give a key to Claude Code or Codex only"))
		return
	}
	if !m.mayTakeEngineKey(ctx, mc.Tenant, mc.Principal) {
		writeRunErr(w, r, forbiddenErr("only a system administrator, or the only person on this server, may use the server's key; sign in with your own account instead"))
		return
	}
	// Adding a key to the vault asks for the step-up adding a provider asks for.
	if err := providerStepUp(r, mc.Principal); err != nil {
		writeRunErr(w, r, err)
		return
	}
	if err := m.requireNamedTool(ctx, mc, src.driver); err != nil {
		writeRunErr(w, r, err)
		return
	}
	key, baseURL, err := engineKey(src)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	account, err := m.adoptEngineKey(withRequestStanding(ctx, mc.Standing), mc.Principal, mc.Tenant, src, key, baseURL)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toProviderAccountDTO(account))
}

// errEngineKeyOwnAccount: the caller's own account of the tool is signed in or on a key
// already. The key never replaces it.
var errEngineKeyOwnAccount = conflictErr("you already have your own account of this tool; it keeps its sign-in")

// adoptEngineKey makes key the caller's own account of src's tool, as ONE act: the
// caller's own account (made now, or the unused one they have), then, in a single
// transaction, a provider record that seals the key and belongs to that account, the
// account put on it, the record's audit and the adoption's. Any failure in that
// transaction rolls all of it back, and the sealed value is withdrawn
// (CreateProviderRecord's compensation): a failure leaves the person where they were.
func (m *Module) adoptEngineKey(ctx context.Context, actor auth.Principal, tenant model.TenantID, src engineKeySource, key, baseURL string) (ProviderAccount, error) {
	if err := m.ownAccountTakesKey(ctx, tenant, actor, src.driver); err != nil {
		return ProviderAccount{}, err
	}
	account, _, err := m.CreateOwnProviderAccount(ctx, actor, tenant, src.driver)
	if err != nil {
		return ProviderAccount{}, err
	}
	facts, _ := driverfacts.Lookup(src.driver)
	_, err = m.CreateProviderRecord(ctx, tenant, CreateProviderRecordInput{
		Kind: facts.OwnKind, DisplayName: facts.Name + " key from the server environment (" + account.Name + ")",
		BaseURL: baseURL, APIKey: key, Actor: actor, ownerAccount: account.Ref,
		within: func(sc store.Scope, rec ProviderRecord) error {
			if err := m.engineKeyStep("bind"); err != nil {
				return err
			}
			if err := bindAdoptedAccount(ctx, sc, tenant, account.Ref, actor.UserID.String(), rec.Ref); err != nil {
				return err
			}
			if err := m.engineKeyStep("audit"); err != nil {
				return err
			}
			event, err := sc.Audit().Append(ctx, model.AuditDraft{
				Actor: orSystem(actor.Actor()), ActorKind: orSystemKind(actor.ActorKind()),
				Action: "sessions.engine_key.adopted", TargetKind: providerProfileKind, TargetID: account.ID,
				Meta: map[string]any{"driver": src.driver, "variable": src.variable, "provider_ref": rec.Ref, "account_ref": account.Ref},
			})
			if err == nil && event.Seq == 0 {
				return errors.New("the engine key adoption audit was not persisted")
			}
			return err
		},
	})
	if err != nil {
		return ProviderAccount{}, err
	}
	return m.GetProviderAccount(ctx, tenant, account.Ref)
}

// handleReleaseEngineKey undoes the caller's own adoption of the engine's key for a tool: the record it was copied into is revoked and its sealed value destroyed, and the caller's own account goes back to its own login, recording the act in the audit log.
func (m *Module) handleReleaseEngineKey(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	src, ok := engineKeySourceFor(strings.ToLower(strings.TrimSpace(chi.URLParam(r, "driver"))))
	if !ok {
		writeRunErr(w, r, badRequest("the server's environment can give a key to Claude Code or Codex only"))
		return
	}
	account, err := m.releaseEngineKey(withRequestStanding(r.Context(), mc.Standing), mc, src)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toProviderAccountDTO(account))
}

// errNoEngineKeyAdopted: the caller has adopted no engine key for the tool, so there is
// nothing of theirs to undo. Another person's adoption answers the same.
var errNoEngineKeyAdopted = &runErr{http.StatusNotFound, "you have adopted no key from the server's environment for this tool"}

// releaseEngineKey undoes the caller's own adoption, as one act: the record revoked (unless
// an administrator revoked it already), the account back on its own login, and the audit,
// in one transaction; the sealed value is destroyed once it commits.
func (m *Module) releaseEngineKey(ctx context.Context, mc api.ModuleContext, src engineKeySource) (ProviderAccount, error) {
	prof, rec, ok, err := m.adoptionOf(ctx, mc, src.driver)
	if err != nil {
		return ProviderAccount{}, err
	}
	if !ok {
		return ProviderAccount{}, errNoEngineKeyAdopted
	}
	var secretRef string
	if err := m.Data.Mutate(ctx, mc.Tenant, func(sc store.Scope) error {
		if rec.State != ProviderRecordRevoked {
			_, ref, err := m.revokeProviderRecordWithin(ctx, sc, mc.Principal, rec.Ref)
			if err != nil {
				return err
			}
			secretRef = ref
		}
		if err := unbindAdoptedAccount(ctx, sc, mc.Tenant, prof.Ref, mc.Principal.UserID.String(), rec.Ref); err != nil {
			return err
		}
		event, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: orSystem(mc.Principal.Actor()), ActorKind: orSystemKind(mc.Principal.ActorKind()),
			Action: "sessions.engine_key.released", TargetKind: providerProfileKind, TargetID: prof.ID,
			Meta: map[string]any{"driver": src.driver, "provider_ref": rec.Ref, "account_ref": prof.Ref},
		})
		if err == nil && event.Seq == 0 {
			return errors.New("the engine key release audit was not persisted")
		}
		return err
	}); err != nil {
		return ProviderAccount{}, err
	}
	m.destroyProviderSecret(ctx, mc.Principal, mc.Tenant, rec.Ref, secretRef)
	return m.GetProviderAccount(ctx, mc.Tenant, prof.Ref)
}

// unbindAdoptedAccount puts the adopter's own account back on its own login, checking it
// is still theirs, active and on the adopted record.
func unbindAdoptedAccount(ctx context.Context, sc store.Scope, tenant model.TenantID, accountRef, owner, recordRef string) error {
	repo, _, err := accountHomeAdmission(ctx, sc, tenant)
	if err != nil {
		return err
	}
	if err := lockOrchestrationProfile(ctx, sc, accountRef); err != nil {
		return err
	}
	rec, err := findProfileRec(ctx, sc, accountRef)
	if err != nil {
		return err
	}
	if rec.String(colPPState) != ProfileActive || rec.String(colPPOwnerRef) != owner ||
		rec.String(colPPAuthSource) != AuthSourceManagedInjection || rec.String(colPPProviderRecordRef) != recordRef {
		return errNoEngineKeyAdopted
	}
	rec[colPPAuthSource] = AuthSourceAccountHome
	rec[colPPProviderRecordRef] = ""
	if _, err := repo.Update(ctx, rec); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("your own account changed while the key was being given back; try again")
		}
		return err
	}
	return nil
}

// sessionsEngineKeyResponses publishes the answers of the three routes.
func sessionsEngineKeyResponses(method, pattern string) (map[string]any, bool) {
	switch {
	case method == http.MethodGet && pattern == "/engine-keys":
		text := oas.Obj("type", "string")
		item := sessionsClosureClosedObject(oas.Obj(
			"driver", text,
			"variable", oas.Obj("type", "string", "description", "The environment variable of the engine that holds the key; the key itself is never published."),
		), "driver", "variable")
		responses := api.GenericModuleResponses()
		responses["200"] = oas.JSONRespSchema("The tools whose key the engine's environment holds, offered to the caller, and whether each person signs in with their own account", sessionsClosureClosedObject(oas.Obj(
			"items", oas.Obj("type", "array", "items", item),
			"per_person", oas.Obj("type", "boolean", "description", "More than one person uses this server: each signs in with their own account."),
		), "items", "per_person"))
		return responses, true
	case method == http.MethodPost && pattern == "/engine-keys/{driver}/adopt":
		responses := api.GenericModuleResponses()
		delete(responses, "200") // the handler answers 201, never the generic 200
		responses["201"] = oas.JSONRespSchema("the caller's own provider account, on the key copied from the engine's environment", sessionsProviderAccountSchema())
		responses["409"] = oas.JSONResp("the caller's own account of this tool is signed in or on a key already, or the endpoint the engine names for the key cannot be registered")
		responses["503"] = oas.JSONResp("the provider vault, or the sign-in of the caller's own account, cannot be read")
		return responses, true
	case method == http.MethodPost && pattern == "/engine-keys/{driver}/release":
		responses := api.GenericModuleResponses()
		responses["200"] = oas.JSONRespSchema("the caller's own provider account, back on its own login", sessionsProviderAccountSchema())
		responses["404"] = oas.JSONResp("the caller has adopted no key from the engine's environment for this tool")
		return responses, true
	}
	return nil, false
}

// bindAdoptedAccount puts the adopter's own account on the record adopted into it. It is
// the one binding a person's own record takes (validateRecordBinding refuses every other),
// so it checks here what the adoption promised: the account is active, the adopter's own,
// on its own login and on no key.
func bindAdoptedAccount(ctx context.Context, sc store.Scope, tenant model.TenantID, accountRef, owner, recordRef string) error {
	repo, _, err := accountHomeAdmission(ctx, sc, tenant)
	if err != nil {
		return err
	}
	if err := lockOrchestrationProfile(ctx, sc, accountRef); err != nil {
		return err
	}
	rec, err := findProfileRec(ctx, sc, accountRef)
	if err != nil {
		return err
	}
	if rec.String(colPPState) != ProfileActive || rec.String(colPPOwnerRef) != owner ||
		rec.String(colPPAuthSource) != AuthSourceAccountHome || rec.String(colPPProviderRecordRef) != "" {
		return errEngineKeyOwnAccount
	}
	rec[colPPAuthSource] = AuthSourceManagedInjection
	rec[colPPProviderRecordRef] = recordRef
	if _, err := repo.Update(ctx, rec); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("your own account changed while the key was being taken; try again")
		}
		return err
	}
	return nil
}

// engineKeyStep is the test seam of one adoption step: nil outside tests.
func (m *Module) engineKeyStep(step string) error {
	if m.engineKeyFault == nil {
		return nil
	}
	return m.engineKeyFault(step)
}
