// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The record of a secret's use, in Olivares AI Engineer and Business (EDITIONS.md X5): the
// composition root switches it on for an edition that holds session-secrets
// (RecordUsesWhen); elsewhere the store records no use and keeps the last use in memory.
// Every time the engine opens a stored value for a use it is counted, and the first use
// of a secret by a consumer (a session, or, outside one, a kind of use and the consumer it
// names) gets one entry in the signed record of the secret's organization, secret.use, with
// the person, the session and the secret's name, never its value. The store keeps the rest
// in place (model.SecretUseTally): per secret and consumer, the first use, the last use and
// the number of uses, and the secret's row keeps the latest use as its last
// (model.SecretLastUse). So every use is counted and no use writes a line of its own: the
// record holds one entry per secret and consumer, however often it is used, and the counts
// are the same after a restart. The entry, the last use and the count are written BEFORE the
// value is returned, and a use whose entry, last use or count cannot be written is
// refused. A deployment-wide secret's record is the auth partition's own, so the entry and
// the first count are one transaction; a tenant's secret is recorded in the tenant's record
// first. The engine remembers the latest secretUseMemory consumers it has written an entry
// for. It asks the store about a session it forgot (a restart, or the oldest ones of an
// engine that runs for months), so an entry is written once per secret and session; a use
// outside a session keeps its entry once per engine start. A reveal, an
// authenticator code and the engine's use of a person's own vault item keep their own
// entries (secret.reveal, secret.totp, secret.own_use), written at every opening, and set
// the last use and the count too.

// SecretUseKind is what a secret was opened for.
type SecretUseKind string

const (
	// SecretUseSession: handed to a session, at its launch or resume.
	SecretUseSession SecretUseKind = "session"
	// SecretUseMCP: an MCP server's credential.
	SecretUseMCP SecretUseKind = "mcp"
	// SecretUsePublish: a Git publication's credential.
	SecretUsePublish SecretUseKind = "publish"
	// SecretUseConnection: a connection's credential.
	SecretUseConnection SecretUseKind = "connection"
	// SecretUseConnector: a store: reference in a connector's or a feature's configuration.
	SecretUseConnector SecretUseKind = "connector"
	// SecretUseEngine: the engine's own use (a provider key, backup protection, a
	// deployment, a key the engine keeps). Resolve means this kind.
	SecretUseEngine SecretUseKind = "engine"
	// SecretUseReveal: a person read their own vault item, or took its code.
	SecretUseReveal SecretUseKind = "reveal"
)

// SecretUse says who a secret is opened for. Every field but Kind is optional; an
// empty Kind is SecretUseEngine. None of them is ever a value or derived from one.
type SecretUse struct {
	// Kind is what the secret is opened for.
	Kind SecretUseKind
	// Person is the account the use is for; zero for the engine's own use, which the
	// record attributes to the engine.
	Person model.ID
	// Session is the session the use is for.
	Session string
	// Grant is the grant the secret reached the session through.
	Grant string
	// Department is the person's department, where departments exist.
	Department string
	// Via names the consumer: the MCP server, the repository, the connector.
	Via string
}

// Record actions of a use.
const (
	secretUseAction        = "secret.use"
	secretUseRefusedAction = "secret.use.refused"
)

// WithSecretUse returns ctx carrying use, for a port whose signature cannot name it
// (a module's vault or custody port, which the Business build overlays). The caller
// sets it on the one call that opens the secret; the port's implementation reads it
// with SecretUseFrom.
func WithSecretUse(ctx context.Context, use SecretUse) context.Context {
	return context.WithValue(ctx, secretUseContextKey{}, use)
}

// SecretUseFrom returns the use ctx carries, with kind when it names none, or a use of
// kind with nothing else.
func SecretUseFrom(ctx context.Context, kind SecretUseKind) SecretUse {
	use, _ := ctx.Value(secretUseContextKey{}).(SecretUse)
	if use.Kind == "" {
		use.Kind = kind
	}
	return use
}

type secretUseContextKey struct{}

// errUseNotRecorded ends a use whose entry could not be written.
var errUseNotRecorded = errors.New("auth: the secret was not opened because its use could not be written to the record")

// ErrSecretDoesNotOpen is a stored value the sealer could not open. It stands for the
// sealer's own error, which a use's caller never sees.
var ErrSecretDoesNotOpen = errors.New("auth: the stored value does not open with this engine's key and scope")

// The reasons a refused use gives, in words that never carry a value.
const (
	refusedNoSecret    = "no such secret"
	refusedNoSealer    = "no sealer is wired to open it"
	refusedBadName     = "not a name the store resolves"
	refusedDoesNotOpen = "the store could not open it"
	refusedUnreadable  = "the store could not be read"
	// SecretRefusedNoGrant is the reason of a use its caller refused because no grant
	// covers the person (RefuseUse).
	SecretRefusedNoGrant = "no grant"
)

// ResolveFor opens a secret's value for use, after the record holds the use (Resolve
// is ResolveFor for the engine's own use). It fails closed like Resolve, and a
// refused use is recorded too: who, which secret, and why, without a value.
func (s *SecretStore) ResolveFor(ctx context.Context, scope model.TenantID, name string, use SecretUse) ([]byte, error) {
	return s.resolveFor(ctx, scope, name, use, false)
}

// ResolveACMEDNSCredential opens an engine-managed DNS credential only for the
// certificate worker. Configurable store references always use ResolveFor.
func (s *SecretStore) ResolveACMEDNSCredential(ctx context.Context, actor Principal, name string) ([]byte, error) {
	if !isCertificateOperator(actor) || !acmeDNSCredential(GlobalSecretScope, name) {
		return nil, ClientErrorf(ErrBadSecretName, "only the certificate worker may open its DNS credentials")
	}
	return s.resolveFor(ctx, GlobalSecretScope, name, SecretUse{Kind: SecretUseEngine, Via: "server/acme"}, true)
}

func (s *SecretStore) resolveFor(ctx context.Context, scope model.TenantID, name string, use SecretUse, certificateWorker bool) ([]byte, error) {
	if use.Kind == "" {
		use.Kind = SecretUseEngine
	}
	recording := s.recording()
	if !certificateWorker && acmeDNSCredential(scope, name) {
		err := ClientErrorf(ErrBadSecretName, "a certificate DNS credential is not a store reference")
		if recording {
			err = s.refused(ctx, scope, name, model.SecretEntry{}, use, refusedBadName, err)
		}
		return nil, err
	}
	if scope != GlobalSecretScope && strings.HasPrefix(strings.TrimSpace(name), PersonalVaultPrefix) {
		err := ClientErrorf(ErrBadSecretName, "a personal vault item is not a store reference")
		if !recording {
			return nil, err
		}
		return nil, s.refused(ctx, scope, name, model.SecretEntry{}, use, refusedBadName, err)
	}
	row, value, err := s.open(ctx, scope, name)
	if err != nil && !recording {
		if refusalReason(err) == refusedDoesNotOpen && !row.ID.IsZero() {
			err = fmt.Errorf("%w: %q", ErrSecretDoesNotOpen, strings.TrimSpace(name))
		}
		return nil, err
	}
	if !recording {
		s.uses.Store(secretUseKey(row.Scope, row.Name), secretUse{at: model.NewTimestamp(time.Now()), by: SecretUsedByEngine})
		s.consumeOneUseSecret(ctx, scope, row.Name)
		return value, nil
	}
	if err != nil {
		reason := refusalReason(err)
		switch {
		case reason != refusedDoesNotOpen:
		case row.ID.IsZero(): // the row could not be read: the store's own error, which holds no value
			reason = refusedUnreadable
		default: // the sealer's error is replaced: its text is not the caller's
			err = fmt.Errorf("%w: %q", ErrSecretDoesNotOpen, strings.TrimSpace(name))
		}
		return nil, s.refused(ctx, scope, name, row, use, reason, err)
	}
	if err := s.recordUse(ctx, row, use); err != nil {
		clear(value)
		return nil, fmt.Errorf("%w: %v", errUseNotRecorded, err)
	}
	s.consumeOneUseSecret(ctx, scope, row.Name)
	return value, nil
}

// secretUseMemory is how many recorded uses and refusals the engine remembers so that a
// repeat writes nothing: the latest ones. An engine that runs for months forgets the
// oldest, and a use it forgot is recorded again, as after a restart.
const secretUseMemory = 16384

// remember notes key as recorded, forgetting the oldest key once secretUseMemory are held.
func (s *SecretStore) remember(key string) {
	s.rememberedMu.Lock()
	defer s.rememberedMu.Unlock()
	if s.rememberedKeys == nil {
		s.rememberedKeys = make([]string, secretUseMemory)
	}
	if oldest := s.rememberedKeys[s.rememberedNext]; oldest != "" {
		s.recorded.Delete(oldest)
	}
	s.rememberedKeys[s.rememberedNext] = key
	s.rememberedNext = (s.rememberedNext + 1) % len(s.rememberedKeys)
	s.recorded.Store(key, struct{}{})
}

// secretUseKeyOf is the memory of a recorded use: one per secret and session, or one
// per secret, kind and consumer outside a session.
func secretUseKeyOf(row model.SecretEntry, use SecretUse) string {
	if use.Session != "" {
		return secretUseKey(row.Scope, row.Name) + "\x00s\x00" + use.Session
	}
	return secretUseKey(row.Scope, row.Name) + "\x00k\x00" + string(use.Kind) + "\x00" + use.Via
}

// recordUse records one use: the first use of a secret by a consumer since this engine
// started writes the record's entry (recordFirstUse), and every use, that one included,
// is counted in its consumer's tally with its last use (countUse), so the entry stays one
// per secret and consumer however often the secret is used.
func (s *SecretStore) recordUse(ctx context.Context, row model.SecretEntry, use SecretUse) error {
	key := secretUseKeyOf(row, use)
	if _, done := s.recorded.Load(key); !done {
		first, err := s.recordFirstUse(ctx, row, use, key)
		if err != nil || first {
			return err
		}
	}
	return s.countUse(ctx, row, use)
}

// recordFirstUse writes the entry, the last use and the first count of a use not yet
// recorded since this engine started, and reports that it did. First uses are serialized
// so a use is recorded once; a use already recorded, and still remembered (secretUseMemory),
// writes no entry: it is counted by the caller.
func (s *SecretStore) recordFirstUse(ctx context.Context, row model.SecretEntry, use SecretUse, key string) (bool, error) {
	s.recordMu.Lock()
	defer s.recordMu.Unlock()
	if _, done := s.recorded.Load(key); done {
		return false, nil
	}
	// A session the store has counted before has its entry already, though this engine has
	// not seen it since it started: the entry is written once per secret and session, not
	// once per start.
	// The engine's own use outside a session keeps its entry once per engine start.
	counted := false
	if use.Session != "" {
		var err error
		if counted, err = s.counted(ctx, row, use); err != nil {
			return false, err
		}
	}
	if counted {
		s.remember(key)
		return false, nil
	}
	last := lastUseOf(use)
	if err := s.writeUse(ctx, row.Scope, secretUseDraft(secretUseAction, row.Scope, row.Name, row.ID, use, ""), row.ID, &last); err != nil {
		return false, err
	}
	s.remember(key)
	return true, nil
}

// counted reports whether the store holds a tally for this secret and consumer.
func (s *SecretStore) counted(ctx context.Context, row model.SecretEntry, use SecretUse) (bool, error) {
	var tallies []model.SecretUseTally
	if err := s.st.AuthView(ctx, func(as store.AuthScope) (err error) {
		tallies, err = as.SecretUseTallies(ctx, row.ID)
		return err
	}); err != nil {
		return false, err
	}
	for _, t := range tallies {
		if use.Session != "" && t.Session == use.Session {
			return true, nil
		}
		if use.Session == "" && t.Session == "" && t.Kind == string(use.Kind) && t.Via == use.Via {
			return true, nil
		}
	}
	return false, nil
}

// countUse counts a use whose entry is already in the record: its consumer's tally and the
// secret's last use, in one transaction, written before the value is returned.
func (s *SecretStore) countUse(ctx context.Context, row model.SecretEntry, use SecretUse) error {
	last := lastUseOf(use)
	return s.st.AuthMutate(ctx, func(as store.AuthScope) error {
		return as.RecordSecretUse(ctx, row.ID, last)
	})
}

// SecretUseCount is what the store keeps of one consumer's uses of one secret: the first
// use, the last use and how many there were. It names the secret and the person or the
// session, never the value.
type SecretUseCount struct {
	// Secret is the secret's name.
	Secret string
	// Kind is what the secret was opened for.
	Kind SecretUseKind
	// Person is the account the uses were for; zero for the engine's own use.
	Person model.ID
	// Session is the session the uses were for; empty outside a session.
	Session string
	// Via names the consumer outside a session.
	Via string
	// FirstAt and LastAt are when the first and the latest use were recorded.
	FirstAt, LastAt model.Timestamp
	// Uses is how many uses were recorded.
	Uses int64
}

func useCountOf(t model.SecretUseTally) SecretUseCount {
	return SecretUseCount{Secret: t.Name, Kind: SecretUseKind(t.Kind), Person: t.Person, Session: t.Session, Via: t.Via,
		FirstAt: t.FirstAt, LastAt: t.LastAt, Uses: t.Uses}
}

// UseCounts lists the uses of the secret name in scope, one per consumer, oldest first
// use first. An absent secret is ErrSecretNotFound. The counts are kept with the store, so
// they are the same after a restart.
func (s *SecretStore) UseCounts(ctx context.Context, scope model.TenantID, name string) ([]SecretUseCount, error) {
	row, ok, err := s.load(ctx, scope, strings.TrimSpace(name))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrSecretNotFound
	}
	var tallies []model.SecretUseTally
	if err := s.st.AuthView(ctx, func(as store.AuthScope) (err error) {
		tallies, err = as.SecretUseTallies(ctx, row.ID)
		return err
	}); err != nil {
		return nil, err
	}
	return sortedUseCounts(tallies), nil
}

// PersonUseCounts lists the uses made for one person, across the secrets of one scope: what
// the person's own sessions and tools opened, and how often.
func (s *SecretStore) PersonUseCounts(ctx context.Context, scope model.TenantID, person model.ID) ([]SecretUseCount, error) {
	var tallies []model.SecretUseTally
	if err := s.st.AuthView(ctx, func(as store.AuthScope) (err error) {
		tallies, err = as.PersonSecretUseTallies(ctx, person, scope)
		return err
	}); err != nil {
		return nil, err
	}
	return sortedUseCounts(tallies), nil
}

func sortedUseCounts(tallies []model.SecretUseTally) []SecretUseCount {
	out := make([]SecretUseCount, 0, len(tallies))
	for _, t := range tallies {
		out = append(out, useCountOf(t))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].FirstAt.Time().Equal(out[j].FirstAt.Time()) {
			return out[i].FirstAt.Time().Before(out[j].FirstAt.Time())
		}
		return out[i].Secret+"\x00"+out[i].Session < out[j].Secret+"\x00"+out[j].Session
	})
	return out
}

// lastUseOf is the last use a use leaves on its secret's row, stamped now.
func lastUseOf(use SecretUse) model.SecretLastUse {
	at := model.NewTimestamp(time.Now())
	return model.SecretLastUse{At: &at, Kind: string(use.Kind), Person: use.Person, Session: use.Session, Via: use.Via}
}

// writeUse appends draft to the record of scope's organization and, when last is not
// nil, sets the secret id's last use. The deployment-wide scope's record is the auth
// partition's, so both commit together; a tenant's record commits first, and a last
// use that then cannot be written fails the call, so the use is refused.
func (s *SecretStore) writeUse(ctx context.Context, scope model.TenantID, draft model.AuditDraft, id model.ID, last *model.SecretLastUse) error {
	mark := func(as store.AuthScope) error {
		if last == nil {
			return nil
		}
		return as.RecordSecretUse(ctx, id, *last)
	}
	if scope == GlobalSecretScope {
		return s.st.AuthMutate(ctx, func(as store.AuthScope) error {
			if err := mark(as); err != nil {
				return err
			}
			_, err := as.Audit().Append(ctx, draft)
			return err
		})
	}
	if s.ledger == nil {
		return store.ErrReadOnly
	}
	if err := s.ledger.Mutate(ctx, scope, func(sc store.Scope) error {
		_, err := sc.Audit().Append(ctx, draft)
		return err
	}); err != nil {
		return err
	}
	if last == nil {
		return nil
	}
	return s.st.AuthMutate(ctx, mark)
}

// recordOpening writes the opening of a person's own vault item: its entry
// (secret.reveal, secret.totp, secret.own_use), in every edition, and where uses are
// recorded the item's last use in the same transaction; elsewhere the last use is kept in
// memory. kind is what the item was opened for: SecretUseReveal when the person was shown
// the value (the last use reads "person"), SecretUseEngine when the engine used it on the
// person's request (it reads "engine").
func (s *SecretStore) recordOpening(ctx context.Context, row model.SecretEntry, actor Principal, action string, kind SecretUseKind) error {
	recording := s.recording()
	if recording {
		// The opening counts in its consumer's tally, created by its first use: openings
		// of one item are serialized with first uses so a tally is created once.
		s.recordMu.Lock()
		defer s.recordMu.Unlock()
	}
	last := lastUseOf(SecretUse{Kind: kind, Person: actor.UserID})
	err := s.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if recording {
			if err := as.RecordSecretUse(ctx, row.ID, last); err != nil {
				return err
			}
		}
		return auditAct(ctx, as, actor, action, secretEntryKind, row.ID)
	})
	if err == nil && !recording {
		use := secretUse{at: *last.At, by: SecretUsedByEngine}
		if kind == SecretUseReveal {
			use.by, use.person = SecretUsedByPerson, last.Person
		}
		s.uses.Store(secretUseKey(row.Scope, row.Name), use)
	}
	return err
}

// RecordUsesWhen sets the question, asked at each use, whether uses go in the record.
// The composition root answers it from the running edition: the record of use is
// Olivares AI Engineer and Business (EDITIONS.md X5, capability session-secrets).
// Without it the store records no use, keeps the last use in memory, and a reveal keeps
// its own entry, as in Community.
func (s *SecretStore) RecordUsesWhen(holds func() bool) { s.recordUses = holds }

// recording reports whether this use goes in the record.
func (s *SecretStore) recording() bool { return s.recordUses != nil && s.recordUses() }

// RefuseUse records a use its caller refused, such as a launch that names a secret no
// grant covers its person for (reason SecretRefusedNoGrant). It opens nothing. The
// error is the record's: a caller refuses the use whatever it is.
func (s *SecretStore) RefuseUse(ctx context.Context, scope model.TenantID, name string, use SecretUse, reason string) error {
	if !s.recording() {
		return nil
	}
	if use.Kind == "" {
		use.Kind = SecretUseEngine
	}
	return s.recordRefusal(ctx, scope, name, model.SecretEntry{}, use, reason)
}

// refused records a use the store refused and returns cause, saying so when the
// refusal could not be recorded.
func (s *SecretStore) refused(ctx context.Context, scope model.TenantID, name string, row model.SecretEntry, use SecretUse, reason string, cause error) error {
	if err := s.recordRefusal(ctx, scope, name, row, use, reason); err != nil {
		return fmt.Errorf("%w (the refusal could not be written to the record: %v)", cause, err)
	}
	return cause
}

// recordRefusal writes a refused use once per secret, use and reason since this engine
// started. The entry names the secret only when the store holds one by that name: a
// name nobody registered may be a mistyped value, and a value never reaches the record.
func (s *SecretStore) recordRefusal(ctx context.Context, scope model.TenantID, name string, row model.SecretEntry, use SecretUse, reason string) error {
	if row.ID.IsZero() && reason != refusedNoSecret {
		if found, ok, err := s.load(ctx, scope, strings.TrimSpace(name)); err == nil && ok {
			row = found
		}
	}
	key := secretUseKey(scope, "") + "\x00refused\x00" + reason + "\x00" + string(use.Kind) + "\x00" + use.Session + "\x00" + use.Via
	if !row.ID.IsZero() {
		key = secretUseKeyOf(row, use) + "\x00refused\x00" + reason
	} else {
		name = ""
	}
	if _, done := s.recorded.Load(key); done {
		return nil
	}
	if err := s.writeUse(ctx, scope, secretUseDraft(secretUseRefusedAction, scope, name, row.ID, use, reason), row.ID, nil); err != nil {
		return err
	}
	s.remember(key)
	return nil
}

// refusalReason says why the store refused a use.
func refusalReason(err error) string {
	switch {
	case errors.Is(err, ErrSecretNotFound):
		return refusedNoSecret
	case errors.Is(err, ErrNoSecretSealer):
		return refusedNoSealer
	case errors.Is(err, ErrBadSecretName):
		return refusedBadName
	default:
		return refusedDoesNotOpen
	}
}

// secretUseDraft is the record entry of a use: the person, or the engine when there is
// none, and the secret's entry as its target; the details name the secret, its
// organization, the kind of use and what the use knows, never a value.
func secretUseDraft(action string, scope model.TenantID, name string, target model.ID, use SecretUse, reason string) model.AuditDraft {
	draft := model.AuditDraft{Actor: model.ActorSystem, ActorKind: model.ActorSystem,
		Action: action, TargetKind: secretEntryKind, TargetID: target}
	if !use.Person.IsZero() {
		draft.Actor, draft.ActorKind = "user:"+use.Person.String(), model.ActorUser
	}
	meta := map[string]any{"organization": scope.String(), "kind": string(use.Kind)}
	for k, v := range map[string]string{"secret": name, "session": use.Session, "grant": use.Grant,
		"department": use.Department, "via": use.Via, "reason": reason} {
		if v != "" {
			meta[k] = v
		}
	}
	draft.Meta = meta
	return draft
}

// OpenEveryForMasking opens the value of every secret the store holds, of the whole
// deployment and of every organization, a person's own vault item included, hands each to fn
// and returns how many: what a backup masks out of the copies it carries of the tools' homes
// (COURSE.md: «No secret that Olivares AI holds appears in plain text in ... a backup»). A
// backup is one audited act: these openings are not uses one by one, since no value leaves the
// engine; the backup records itself once, with this count. Each value is cleared once fn
// returns. A value that does not open fails the call after the others are handed, naming how
// many, never a value: the caller cannot mask what it could not open.
func (s *SecretStore) OpenEveryForMasking(ctx context.Context, fn func(value []byte)) (int, error) {
	return OpenEveryStoredValue(ctx, s.st, s.sealer, fn)
}

// OpenEveryStoredValue is OpenEveryForMasking for any reader of the store, a backup the CLI
// takes beside a live engine included: every secret of the auth partition (the key check row
// excepted) opened with sealer, handed to fn and cleared, and nothing written. A store that
// holds a secret and no sealer to open it is ErrNoSecretSealer; one that holds none has nothing
// to open.
func OpenEveryStoredValue(ctx context.Context, st authViewer, sealer SecretSealer, fn func(value []byte)) (int, error) {
	var rows []model.SecretEntry
	if err := st.AuthView(ctx, func(as store.AuthScope) (err error) {
		rows, err = drainList(ctx, as.Secrets().List, model.Query{})
		return err
	}); err != nil {
		return 0, err
	}
	opened, failed := 0, 0
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return opened, err
		}
		if isSecretKeyCheck(row) {
			continue
		}
		if sealer == nil {
			return opened, ErrNoSecretSealer
		}
		value, err := sealer.Open(ctx, row.Scope, row.ValueSealed)
		if err != nil {
			failed++
			continue
		}
		fn(value)
		// A vault item is stored as one document, and a person pastes its fields one by one:
		// each secret field is a value of its own.
		if row.Scope != GlobalSecretScope && strings.HasPrefix(row.Name, PersonalVaultPrefix) {
			for _, field := range vaultItemSecrets(string(value)) {
				b := []byte(field)
				fn(b)
				clear(b)
			}
		}
		clear(value)
		opened++
	}
	if failed > 0 {
		return opened, fmt.Errorf("auth: %d stored values do not open with this key, so they cannot be masked", failed)
	}
	return opened, nil
}
