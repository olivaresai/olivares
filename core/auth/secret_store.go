// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The RUNTIME SECRET STORE: the store-backed, sealed replacement for an
// operator secret that used to live by VALUE in a config file. A named secret's
// value is sealed at rest (an AES-256-GCM SecretSealer bound to the scope, never
// the cleartext, never a one-way hash — the engine must replay the real value to
// the connector at Open) and carries a non-secret hint for display. The engine's
// reference resolver (core/secret) turns a `store:<name>` config reference into
// the opened value at Open, so the literal secret never has to be in the operator
// file. The CRUD here is the console/CLI authoring surface; it mirrors the
// managed-SSO FederationService sealed-CRUD pattern (same package helpers:
// auditAct, byEq, drainList, fingerprint).
//
// Like FederationConfig the rows live in the system tenant and are reachable ONLY
// through the auth partition (store.AuthScope.Secrets), so a module — holding no
// Store — can never read a secret value. The scope axis is global-vs-per-tenant stores and resolves a single GLOBAL scope (GlobalSecretScope).

// GlobalSecretScope is the deployment-wide secret scope — the only scope
// resolves. The column is present from day one so per-tenant secrets are additive.
var GlobalSecretScope = model.SystemTenantID

// secretEntryKind is the audit target kind for secret mutations.
const secretEntryKind model.Kind = "core.secret_entry"

// maxSecretNameLen bounds a secret name (a non-secret handle, not the value).
const maxSecretNameLen = 256

var (
	// ErrNoSecretSealer is returned when a secret must be sealed/opened but no
	// sealer is wired (fail-closed; never store or accept cleartext).
	ErrNoSecretSealer = errors.New("auth: no secret sealer wired; cannot store or open a secret value")
	// ErrSecretNotFound means no secret exists for the (scope, name).
	ErrSecretNotFound = errors.New("auth: no such secret")
	// ErrBadSecretName is returned for an empty or malformed secret name.
	ErrBadSecretName = errors.New("auth: invalid secret name")
	// ErrEmptySecretValue is returned when creating a new secret with no value.
	ErrEmptySecretValue = errors.New("auth: a new secret requires a value")
	// ErrSecretTooShort is a new value shorter than MinSecretValue for any stored secret but
	// a person's vault item.
	ErrSecretTooShort = errors.New("auth: a secret needs at least 8 characters")
	// ErrSecretExists is returned by Create for a name the scope already holds.
	ErrSecretExists = errors.New("auth: the secret already exists")
)

// SecretSealer seals/opens a secret value at rest, bound to its scope as AAD so a
// ciphertext cannot be replayed across scopes. The composition root implements it
// over an engine-held key (cmd/olivares); the core never sees key material. Same
// shape as FederationSealer / eventing.SecretSealer, but a distinct AAD purpose
// and a distinct key, so a sealed secret cannot be opened as an SSO secret.
type SecretSealer interface {
	Seal(ctx context.Context, scope model.TenantID, plaintext []byte) (string, error)
	Open(ctx context.Context, scope model.TenantID, sealed string) ([]byte, error)
}

// SecretView is the non-secret read shape: the name, a fingerprint hint and
// metadata — never the value.
type SecretView struct {
	Name        string
	Hint        string
	Description string
	CreatedAt   model.Timestamp
	UpdatedAt   model.Timestamp
	// LastUsedAt is when the value's last recorded use was, and UsedBy what opened
	// it (SecretUsedByEngine or SecretUsedByPerson). LastUsedByPerson is the person
	// that use was for and LastUsedInSession its session; each is zero when unknown.
	// They are kept with the row and written only with the record's entry of the use
	// (secret_use.go), so they survive a restart.
	LastUsedAt        model.Timestamp
	UsedBy            string
	LastUsedByPerson  model.ID
	LastUsedInSession string
}

// What opened a secret's value, as SecretView.UsedBy says it.
const (
	// SecretUsedByEngine: the engine resolved a store: reference (a connector, a
	// provider, a session, a deployment).
	SecretUsedByEngine = "engine"
	// SecretUsedByPerson: a person read the value back or took an authenticator code.
	SecretUsedByPerson = "person"
)

// SecretStore owns the runtime secret store: sealed CRUD over the auth partition
// plus the Resolve path the engine's reference resolver consumes.
type SecretStore struct {
	st     authStorage
	sealer SecretSealer
	// keyLost is why there is no sealer when the start found the store's key lost
	// (UseLostKey); nil otherwise.
	keyLost    error
	fallbackFP fallbackFingerprint
	// ledger writes the record of a tenant's secret in that tenant's own record.
	ledger interface {
		Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error
	}
	// recordUses says, at each use, whether uses go in the record (secret_use.go). The
	// composition root sets it from the running edition (RecordUsesWhen); nil records
	// none, as in Community.
	recordUses func() bool
	// recorded holds the uses (and refusals) already in the record since this engine
	// started (secretUseKeyOf), so a repeated use changes nothing stored. recordMu
	// serializes first uses, so each is recorded once. It holds at most the latest
	// secretUseMemory keys: rememberedKeys is the ring of them, oldest first at
	// rememberedNext, guarded by rememberedMu (remember).
	recorded       sync.Map
	recordMu       sync.Mutex
	rememberedMu   sync.Mutex
	rememberedKeys []string
	rememberedNext int
	// uses holds each secret's last use since the engine started while uses are not
	// recorded, keyed by secretUseKey: such a read changes nothing stored.
	uses sync.Map
}

// secretUse is one secret's last use kept in memory, in SecretStore.uses.
type secretUse struct {
	at model.Timestamp
	by string
	// person is who read a vault item back (by SecretUsedByPerson): its owner, the only
	// reader Community admits, so their own list says «You», never «Another person». An
	// engine use keeps no person or session: that record is the recorder's.
	person model.ID
}

func secretUseKey(scope model.TenantID, name string) string {
	return scope.String() + "\x00" + name
}

// view is the row's non-secret view with its last use: the recorded one, or a later
// one this engine kept in memory while uses were not recorded.
func (s *SecretStore) view(e model.SecretEntry) SecretView {
	v := toSecretView(e)
	if u, ok := s.uses.Load(secretUseKey(e.Scope, e.Name)); ok && u.(secretUse).at.Time().After(v.LastUsedAt.Time()) {
		v.LastUsedAt, v.UsedBy = u.(secretUse).at, u.(secretUse).by
		v.LastUsedByPerson, v.LastUsedInSession = u.(secretUse).person, ""
	}
	return v
}

// NewSecretStore builds the service. A nil sealer makes writes fail closed (a
// secret can never be stored or opened in cleartext) — reads of metadata still
// work, but Put/Resolve return ErrNoSecretSealer.
func NewSecretStore(st store.Store, sealer SecretSealer) *SecretStore {
	return &SecretStore{st: st, ledger: st, sealer: sealer}
}

// SecretStoreKeyLost is the remedy case (RemedyCase) of a write or a read the store refuses
// because the start found the key its secrets are sealed under lost: its file empty, cut
// short or gone, as a power cut leaves it, with secrets sealed under it.
const SecretStoreKeyLost = "secret_store_key_lost"

// UseLostKey says why this store has no sealer: the start found its key lost (cause, the
// sentence that names the file, what is lost and the command that starts over). Every
// refusal for want of a sealer then carries it, and is still ErrNoSecretSealer.
func (s *SecretStore) UseLostKey(cause error) { s.keyLost = cause }

// noSealer is the refusal of an operation that needs the sealer this store lacks.
func (s *SecretStore) noSealer() error {
	if s.keyLost != nil {
		return secretStoreKeyLostError{cause: s.keyLost}
	}
	return ErrNoSecretSealer
}

// secretStoreKeyLostError is ErrNoSecretSealer when the start found the store's key lost.
type secretStoreKeyLostError struct{ cause error }

func (e secretStoreKeyLostError) Error() string {
	return ErrNoSecretSealer.Error() + ": " + e.cause.Error()
}
func (e secretStoreKeyLostError) Is(target error) bool { return target == ErrNoSecretSealer }
func (e secretStoreKeyLostError) Unwrap() error        { return e.cause }
func (e secretStoreKeyLostError) RemedyCase() string   { return SecretStoreKeyLost }

// SealerWired reports whether a sealer is available (so the API/CLI can surface an
// honest "secret writes disabled" posture rather than failing per request).
func (s *SecretStore) SealerWired() bool { return s.sealer != nil }

// SealerRemedyCase is the remedy case of the sealer this store lacks: SecretStoreKeyLost
// when the start found the store's key lost, "" while the sealer is wired or no cause is known.
func (s *SecretStore) SealerRemedyCase() string {
	if s.sealer == nil && s.keyLost != nil {
		return SecretStoreKeyLost
	}
	return ""
}

func (s *SecretStore) secretFingerprint(scope model.TenantID, name string, plaintext []byte) string {
	return secretFingerprintWith(s.sealer, &s.fallbackFP, scope, name, plaintext)
}

// ValidateSecretName reports a non-empty message when name is not a valid secret
// handle. A name is a non-secret reference target (`store:<name>`): printable,
// bounded, and free of whitespace and the ':' that would split the reference.
func ValidateSecretName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "secret name is required"
	}
	if len(name) > maxSecretNameLen {
		return "secret name too long"
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '-' || r == '/':
		default:
			return "secret name may use only letters, digits and . _ - /"
		}
	}
	return ""
}

func (s *SecretStore) load(ctx context.Context, scope model.TenantID, name string) (model.SecretEntry, bool, error) {
	var (
		out model.SecretEntry
		ok  bool
	)
	if isSecretKeyCheck(model.SecretEntry{Scope: scope, Name: strings.TrimSpace(name)}) {
		return out, false, nil // the check value of the store's key is no secret
	}
	err := s.st.AuthView(ctx, func(as store.AuthScope) error {
		rows, _, err := as.Secrets().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "scope", Op: model.OpEq, Value: scope.String()},
			{Column: "name", Op: model.OpEq, Value: name},
		}, Limit: 1})
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			out, ok = rows[0], true
		}
		return nil
	})
	return out, ok, err
}

// Get returns the non-secret view for a secret, ok=false if none.
func (s *SecretStore) Get(ctx context.Context, scope model.TenantID, name string) (SecretView, bool, error) {
	row, ok, err := s.load(ctx, scope, name)
	if err != nil || !ok {
		return SecretView{}, ok, err
	}
	return s.view(row), true, nil
}

// List returns the non-secret views for every secret in a scope, sorted by name.
func (s *SecretStore) List(ctx context.Context, scope model.TenantID) ([]SecretView, error) {
	var rows []model.SecretEntry
	err := s.st.AuthView(ctx, func(as store.AuthScope) error {
		all, lerr := drainList(ctx, as.Secrets().List, byEq("scope", scope.String(), 0))
		if lerr != nil {
			return lerr
		}
		rows = all
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]SecretView, 0, len(rows))
	for _, r := range rows {
		if !isSecretKeyCheck(r) {
			out = append(out, s.view(r))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Put creates or updates a secret, sealing the supplied value. An empty value on
// an EXISTING secret keeps the stored sealed value (so editing the description
// never forces re-entering the secret); an empty value on a NEW secret is refused.
// Deny-closed: a write with no sealer wired is refused (never cleartext).
func (s *SecretStore) Put(ctx context.Context, actor Principal, scope model.TenantID, name, value, description string) (SecretView, error) {
	return s.put(ctx, actor, scope, name, value, description, nil, "")
}

// put is Put with two more inputs: the configuration authority a guarded write pins, and a
// non-secret hint to store in place of the value's fingerprint (a vault item's kind).
func (s *SecretStore) put(ctx context.Context, actor Principal, scope model.TenantID, name, value, description string, authority *configurationAuthority, hint string) (SecretView, error) {
	name = strings.TrimSpace(name)
	if msg := ValidateSecretName(name); msg != "" {
		return SecretView{}, ClientErrorf(ErrBadSecretName, "%s", msg)
	}
	if err := refuseReservedSecret(actor, scope, name); err != nil {
		return SecretView{}, err
	}
	if err := refuseVaultNameInDeploymentStore(scope, name); err != nil {
		return SecretView{}, err
	}
	if value != "" && s.sealer == nil {
		return SecretView{}, s.noSealer()
	}
	if err := refuseShortSecret(scope, name, value); err != nil {
		return SecretView{}, err
	}
	existing, found, err := s.load(ctx, scope, name)
	if err != nil {
		return SecretView{}, err
	}
	next := existing
	next.Scope = scope
	next.Name = name
	next.Description = description
	if value != "" {
		if s.sealer == nil {
			return SecretView{}, s.noSealer()
		}
		sealed, serr := s.sealer.Seal(ctx, scope, []byte(value))
		if serr != nil {
			return SecretView{}, serr
		}
		next.ValueSealed, next.Hint = sealed, s.secretFingerprint(scope, name, []byte(value))
		if hint != "" {
			next.Hint = hint
		}
	} else if !found {
		return SecretView{}, ErrEmptySecretValue
	}

	var committed model.SecretEntry
	err = s.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if authority != nil {
			if err := authority.pin(ctx, as); err != nil {
				return err
			}
		}
		if value != "" {
			if err := keepSecretKeyCheck(ctx, as, s.sealer, "first_seal"); err != nil {
				return err
			}
		}
		var (
			saved model.SecretEntry
			werr  error
		)
		if found {
			saved, werr = as.Secrets().Update(ctx, next)
		} else {
			saved, werr = as.Secrets().Create(ctx, next)
		}
		if werr != nil {
			return werr
		}
		committed = saved
		if authority != nil {
			return authority.auditAndFinalize(ctx, as, "secret.put", secretEntryKind, saved.ID)
		}
		return auditAct(ctx, as, actor, "secret.put", secretEntryKind, saved.ID)
	})
	if err != nil {
		return SecretView{}, err
	}
	if authority != nil {
		return toSecretView(committed), nil
	}
	view, _, err := s.Get(ctx, scope, name)
	return view, err
}

// MinSecretValue is the shortest value, in bytes, a stored secret may have: a shorter one
// cannot be told from ordinary text, so nothing can mask it out of a tool's files, a
// transcript or a backup.
const MinSecretValue = 8

// refuseShortSecret refuses a new value shorter than MinSecretValue bytes for every stored
// secret but a person's vault item, which is a document whose short fields a backup counts
// instead. A value already stored stays readable and removable, and keeping it (an empty new
// value) is not refused.
func refuseShortSecret(scope model.TenantID, name, value string) error {
	if value == "" || len(value) >= MinSecretValue {
		return nil
	}
	if scope != GlobalSecretScope && strings.HasPrefix(name, PersonalVaultPrefix) {
		return nil
	}
	return ClientErrorf(ErrSecretTooShort, "%s needs at least %d characters: a shorter secret cannot be told from ordinary text, so nothing could mask it out of a transcript or a backup. Store a longer value", name, MinSecretValue)
}

// Create stores a new secret and refuses a name the scope already holds with
// ErrSecretExists, never replacing it: the first writer of a name wins, also when several
// write it at once (the check and the write are one transaction, and the store's unique
// name refuses a second row). Put is the create-or-update. An engine that makes its own
// key on first use writes it with Create, then reads what the store holds.
func (s *SecretStore) Create(ctx context.Context, actor Principal, scope model.TenantID, name, value, description string) (SecretView, error) {
	name = strings.TrimSpace(name)
	if msg := ValidateSecretName(name); msg != "" {
		return SecretView{}, ClientErrorf(ErrBadSecretName, "%s", msg)
	}
	if err := refuseReservedSecret(actor, scope, name); err != nil {
		return SecretView{}, err
	}
	if err := refuseVaultNameInDeploymentStore(scope, name); err != nil {
		return SecretView{}, err
	}
	if value == "" {
		return SecretView{}, ErrEmptySecretValue
	}
	if s.sealer == nil {
		return SecretView{}, s.noSealer()
	}
	if err := refuseShortSecret(scope, name, value); err != nil {
		return SecretView{}, err
	}
	sealed, err := s.sealer.Seal(ctx, scope, []byte(value))
	if err != nil {
		return SecretView{}, err
	}
	err = s.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := keepSecretKeyCheck(ctx, as, s.sealer, "first_seal"); err != nil {
			return err
		}
		held, _, err := as.Secrets().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "scope", Op: model.OpEq, Value: scope.String()},
			{Column: "name", Op: model.OpEq, Value: name},
		}, Limit: 1})
		if err != nil {
			return err
		}
		if len(held) > 0 {
			return ErrSecretExists
		}
		saved, err := as.Secrets().Create(ctx, model.SecretEntry{
			Scope: scope, Name: name, Description: description, ValueSealed: sealed, Hint: s.secretFingerprint(scope, name, []byte(value)),
		})
		if errors.Is(err, store.ErrConflict) {
			return ErrSecretExists
		}
		if err != nil {
			return err
		}
		return auditAct(ctx, as, actor, "secret.put", secretEntryKind, saved.ID)
	})
	if err != nil {
		return SecretView{}, err
	}
	view, _, err := s.Get(ctx, scope, name)
	return view, err
}

// Delete removes a secret. A reference to a deleted secret then fails closed at
// resolution (a connector cannot wire), which is the intended effect of removing
// a credential. Returns ErrSecretNotFound if there is nothing to delete.
func (s *SecretStore) Delete(ctx context.Context, actor Principal, scope model.TenantID, name string) error {
	if err := refuseReservedSecret(actor, scope, name); err != nil {
		return err
	}
	row, found, err := s.load(ctx, scope, name)
	if err != nil {
		return err
	}
	if !found {
		return ErrSecretNotFound
	}
	err = s.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if derr := as.Secrets().Delete(ctx, row.ID); derr != nil {
			return derr
		}
		return auditAct(ctx, as, actor, "secret.delete", secretEntryKind, row.ID)
	})
	if err == nil {
		// A secret made again under this name is a new secret: its first use is recorded.
		prefix := secretUseKey(row.Scope, row.Name) + "\x00"
		s.uses.Delete(secretUseKey(row.Scope, row.Name))
		s.recorded.Range(func(k, _ any) bool {
			if strings.HasPrefix(k.(string), prefix) {
				s.recorded.Delete(k)
			}
			return true
		})
	}
	return err
}

// reservedSecretNames holds the deployment-wide names the engine itself writes.
var reservedSecretNames sync.Map

// ReserveSecretName marks a deployment-wide secret the engine creates and owns, such as an
// add-on's private key. Only an engine path (NewSystemOperator) may then write or delete it;
// a person's put or rm, from the CLI or the API, is refused. Call it from init.
func ReserveSecretName(name string) { reservedSecretNames.Store(strings.TrimSpace(name), struct{}{}) }

func acmeDNSCredential(scope model.TenantID, name string) bool {
	name = strings.TrimSpace(name)
	return scope == GlobalSecretScope && (name == model.ACMETokenSecret || strings.HasPrefix(name, model.ACMESecretPrefix))
}

func isCertificateOperator(p Principal) bool {
	return p.IsSystemOperator() && p.localVia == "server/acme"
}

func refuseReservedSecret(actor Principal, scope model.TenantID, name string) error {
	if acmeDNSCredential(scope, name) && !isCertificateOperator(actor) {
		return ClientErrorf(ErrBadSecretName, "only the certificate worker may change a DNS credential")
	}
	if scope != GlobalSecretScope || actor.IsSystemOperator() {
		return nil
	}
	name = strings.TrimSpace(name)
	if _, reserved := reservedSecretNames.Load(name); reserved {
		return ClientErrorf(ErrBadSecretName, "%q is managed by the engine and cannot be changed or removed by hand", name)
	}
	return nil
}

// PersonalVaultPrefix opens a person's own namespace in a tenant scope:
// vault/<user-id>/<item>. Such an item is read back by its owner through Reveal and
// is never a `store:` reference. The deployment-wide scope has no such rule: an
// operator's own `vault/token` is an ordinary global secret.
const PersonalVaultPrefix = "vault/"

// IsReservedVaultName reports whether name is vault/<id>/<item> with <id> a user or vault id: an
// organization's vault item, which never belongs in the deployment store (GlobalSecretScope).
// An operator's own short name such as vault/token is not one.
func IsReservedVaultName(name string) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(name), PersonalVaultPrefix)
	if !ok {
		return false
	}
	owner, item, ok := strings.Cut(rest, "/")
	if !ok || strings.TrimSpace(item) == "" {
		return false
	}
	_, err := model.ParseID(owner)
	return err == nil
}

// refuseVaultNameInDeploymentStore refuses a new or changed vault/<id>/... row in the deployment
// store, from any writer (API, CLI, or system operator). Reading, resolving, and deleting a row a
// 1.0.0 store already holds are not writes and stay open.
func refuseVaultNameInDeploymentStore(scope model.TenantID, name string) error {
	if scope == GlobalSecretScope && IsReservedVaultName(name) {
		return ClientErrorf(ErrBadSecretName, "a vault/<id>/... secret belongs in an organization's vault (scope=tenant), not in the deployment secret store; to replace a legacy row, delete it and store it again under another name")
	}
	return nil
}

// IsVaultOwner reports whether p is a person who can own a vault. Only a signed-in
// person is one: a token carries its owner's id but is never that person, neither is a
// superadmin acting for someone else, and neither is an agent session, which is minted
// with its launcher's id.
func IsVaultOwner(p Principal) bool {
	return p.Kind == KindUser && !p.UserID.IsZero() && p.AgentIdentity == "" && p.SessionIdentity == ""
}

// PersonalVaultName is the entry name of label in p's own vault, and false when p is not
// a person who owns one.
func PersonalVaultName(p Principal, label string) (string, bool) {
	if !IsVaultOwner(p) {
		return "", false
	}
	return PersonalVaultPrefix + p.UserID.String() + "/" + label, true
}

// SharedVaultURIPrefix marks a folder Resource as a shared vault: its URI is
// vault:<name>. Its items are entries named vault/<resource-id>/<item>, one sealed
// ciphertext each, and who may use one is the right the caller holds at that folder
// (grants to users and groups, inheritance and forbids), never a copy per person.
const SharedVaultURIPrefix = "vault:"

// SessionSecretURIPrefix marks a folder Resource as the anchor of a secret that agents use:
// its URI is secret:<name>, the name of the env/ entry it stands for, and a grant of the
// secret is a scoped grant anchored at it (modules/governance session_secrets.go). The
// anchor's row carries the secret's name, and a role reads Resource rows, so a list of
// Resources leaves the anchor out (IsSessionSecretAnchor): a person finds a secret only in
// the secret's own routes, and only one that was granted to them.
const SessionSecretURIPrefix = "secret:"

// IsSessionSecretAnchor reports whether a Resource of this kind and URI is the anchor of a
// secret that agents use, registered or not.
func IsSessionSecretAnchor(kind, uri string) bool {
	return kind == "folder" && strings.HasPrefix(uri, SessionSecretURIPrefix)
}

// open loads a secret and opens its sealed value. It fails closed: a missing sealer is
// ErrNoSecretSealer, a bad name ErrBadSecretName, a missing secret ErrSecretNotFound, a
// value that does not open is the sealer's error. The returned bytes are a fresh copy
// the caller owns.
func (s *SecretStore) open(ctx context.Context, scope model.TenantID, name string) (model.SecretEntry, []byte, error) {
	if s.sealer == nil {
		return model.SecretEntry{}, nil, s.noSealer()
	}
	name = strings.TrimSpace(name)
	if msg := ValidateSecretName(name); msg != "" {
		return model.SecretEntry{}, nil, ClientErrorf(ErrBadSecretName, "%s", msg)
	}
	row, ok, err := s.load(ctx, scope, name)
	if err != nil {
		return model.SecretEntry{}, nil, err
	}
	if !ok {
		return model.SecretEntry{}, nil, ClientErrorf(ErrSecretNotFound, "%q", name)
	}
	value, err := s.sealer.Open(ctx, scope, row.ValueSealed)
	return row, value, err
}

// Resolve opens a secret's sealed value to its plaintext for the engine's own use
// (SecretUseEngine): ResolveFor with no person and no session. It fails closed like
// open, and the use is in the record before the value is returned. A tenant's personal
// vault item is refused: connectors, the deploy executor and providers resolve names a
// tenant administrator chose, and only the item's owner may read it back (Reveal).
// A caller that knows the person or the session calls ResolveFor.
func (s *SecretStore) Resolve(ctx context.Context, scope model.TenantID, name string) ([]byte, error) {
	return s.ResolveFor(ctx, scope, name, SecretUse{Kind: SecretUseEngine})
}

// Reveal opens a secret's sealed value for a person and records the reveal on the
// ledger. It is the one path that hands a stored value to a human; Resolve stays the
// engine's own path to a connector. The ledger entry names the actor and the secret
// entry and never carries the value, and the value is returned only when that entry
// was written: an audit failure refuses the reveal. Like Resolve it fails closed
// (ErrNoSecretSealer, ErrSecretNotFound, the sealer's own error). Whether the actor
// may see this secret is the caller's decision; the API admits only a vault owner.
// isOneUseSessionRequestSecret reports whether name is a single-use secret sealed by
// olivares_request_secret ("sreq/<approvalID>" or "vault/<uid>/sreq_<approvalID>").
func isOneUseSessionRequestSecret(scope model.TenantID, name string) bool {
	if scope == GlobalSecretScope {
		return false
	}
	trimmed := strings.TrimSpace(name)
	if strings.HasPrefix(trimmed, "sreq/") {
		return true
	}
	if rest, ok := strings.CutPrefix(trimmed, PersonalVaultPrefix); ok {
		if _, leaf, ok := strings.Cut(rest, "/"); ok && strings.HasPrefix(leaf, "sreq_") {
			return true
		}
	}
	return false
}

// consumeOneUseSecret removes a single-use session request secret right after its first
// successful resolution or reveal so a replay fails closed with ErrSecretNotFound.
func (s *SecretStore) consumeOneUseSecret(ctx context.Context, scope model.TenantID, name string) {
	if !isOneUseSessionRequestSecret(scope, name) {
		return
	}
	op, err := NewSystemOperator("sessions.request-secret", "one-use session secret consumed")
	if err != nil {
		return
	}
	_ = s.Delete(context.WithoutCancel(ctx), op, scope, name)
}

func (s *SecretStore) Reveal(ctx context.Context, actor Principal, scope model.TenantID, name string) ([]byte, error) {
	if acmeDNSCredential(scope, name) {
		return nil, ClientErrorf(ErrBadSecretName, "a certificate DNS credential cannot be revealed")
	}
	row, value, err := s.open(ctx, scope, name)
	if err != nil {
		return nil, err
	}
	if err := s.recordOpening(ctx, row, actor, "secret.reveal", SecretUseReveal); err != nil {
		clear(value)
		return nil, err
	}
	s.consumeOneUseSecret(ctx, scope, row.Name)
	return value, nil
}

func toSecretView(e model.SecretEntry) SecretView {
	v := SecretView{
		Name: e.Name, Hint: e.Hint, Description: e.Description,
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
	if u := e.LastUse; u.At != nil {
		v.LastUsedAt, v.UsedBy = *u.At, SecretUsedByEngine
		if u.Kind == string(SecretUseReveal) {
			v.UsedBy = SecretUsedByPerson
		}
		v.LastUsedByPerson, v.LastUsedInSession = u.Person, u.Session
	}
	return v
}

// ReconcileSecretHints upgrades any pre-existing unsalted SHA-256 secret hints to
// server-keyed HMAC fingerprints (and clears hex hints on unopenable rows) while
// leaving personal vault kind labels ("login", "login+totp", "note", "totp")
// untouched. When all hints are already reconciled it performs zero writes.
func (s *SecretStore) ReconcileSecretHints(ctx context.Context) error {
	if s.sealer == nil {
		return nil
	}
	var ids []model.ID
	err := s.st.AuthView(ctx, func(as store.AuthScope) error {
		ids = nil
		return store.WalkPages(ctx, as.Secrets().List, model.Query{Limit: rekeyPageSize}, rekeyMaxEntries,
			func(rows []model.SecretEntry) error {
				for _, row := range rows {
					if isSecretKeyCheck(row) || isVaultKindHint(row.Hint) || !isHexFingerprintHint(row.Hint) {
						continue
					}
					val, oerr := s.sealer.Open(ctx, row.Scope, row.ValueSealed)
					_, changed := reconciledHexHint(s.sealer, &s.fallbackFP, row.Scope, row.Name, val, oerr, row.Hint)
					clear(val)
					if changed {
						ids = append(ids, row.ID)
					}
				}
				return nil
			})
	})
	if err != nil || len(ids) == 0 {
		return err
	}
	err = s.st.AuthMutate(ctx, func(as store.AuthScope) error {
		secrets := as.Secrets()
		for _, id := range ids {
			row, gerr := secrets.Get(ctx, id)
			if errors.Is(gerr, store.ErrNotFound) {
				continue
			}
			if gerr != nil {
				return gerr
			}
			if isSecretKeyCheck(row) || isVaultKindHint(row.Hint) || !isHexFingerprintHint(row.Hint) {
				continue
			}
			val, oerr := s.sealer.Open(ctx, row.Scope, row.ValueSealed)
			want, changed := reconciledHexHint(s.sealer, &s.fallbackFP, row.Scope, row.Name, val, oerr, row.Hint)
			clear(val)
			if !changed {
				continue
			}
			row.Hint = want
			if _, uerr := secrets.Update(ctx, row); uerr != nil {
				return uerr
			}
		}
		return nil
	})
	if errors.Is(err, store.ErrNotLeader) || errors.Is(err, store.ErrReadOnly) {
		return nil
	}
	return err
}
