// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"fmt"
	"slices"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// secretEntryDescriptor stores the RUNTIME SECRET STORE: named secrets
// whose value is SEALED at rest. Like the auth catalog entities it is a core
// entity the engine generates and guards, it lives in the system tenant
// (BaseFields.TenantID == SystemTenantID), and it is reached ONLY through the
// auth partition (AuthScope.Secrets) — so a module, holding no Store, can never
// read a secret value. The scope column is the global-vs-per-tenant axis
// stores/resolves the single global scope (SystemTenantID).
//
// value_sealed holds the engine Sealer output (never cleartext, never a one-way
// hash). value_hint is a non-secret fingerprint prefix for display. The unique
// index leads with tenant_id (the system-tenant isolation rule) and pairs scope
// with name, so a secret name is unique within its scope.
var secretEntryDescriptor = model.EntityDescriptor{
	Kind:  "core.secret_entry",
	Table: "secret_entries",
	Fields: []model.FieldSpec{
		pdecl(indexedField("scope", model.KindUUID, false),
			model.None("the tenant scope the value is sealed under: core/auth/secret_store.go:182, core/auth/secret_store.go:258")),
		pdecl(indexedField("name", model.KindText, false),
			model.None("a secret name checked by the name validator: core/auth/secret_store.go:174")),
		pdecl(field("value_sealed", model.KindText, false),
			model.None("sealed ciphertext, produced and opened only by the sealer: core/auth/secret_store.go:189, core/auth/secret_store.go:258")),
		pdecl(field("value_hint", model.KindText, true),
			model.None("a fingerprint of the value, rendered only: core/auth/secret_store.go:193, core/api/handlers_secrets.go:53")),
		pdecl(field("description", model.KindText, true),
			model.None("operator prose, rendered only: core/api/handlers_secrets.go:53")),
	},
	Indexes: []model.IndexSpec{
		{Name: "secret_entries_scope_name_uniq", Columns: []string{"tenant_id", "scope", "name"}, Unique: true},
	},
}

// secretEntryDescriptorV34 adds a secret's last recorded use: when, the kind of use,
// the person and the session. Runtime repositories use it; historical migrations keep
// secretEntryDescriptor frozen. The four columns are written only by RecordSecretUse,
// together with the record's entry of that use.
//
// A person's retirement: last_used_person is evidence of what happened, like the
// actor of a record entry, and grants nothing, so it is not counted and the
// retirement keeps it (model.ClassEvidence). The record's own entries carry the
// same person.
var secretEntryDescriptorV34 = func() model.EntityDescriptor {
	d := secretEntryDescriptor
	d.Fields = append(slices.Clone(d.Fields),
		field("last_used_at", model.KindTimestamp, true),
		pdecl(field("last_used_kind", model.KindText, true),
			model.None("the kind of a recorded use, a fixed word, read only to say engine or person: core/auth/secret_use.go:34, core/auth/secret_store.go:456")),
		pdecl(field("last_used_person", model.KindUUID, true),
			model.Ref(model.EncodeUserID, model.ClassEvidence)),
		pdecl(field("last_used_session", model.KindText, true),
			model.None("the id of the session a use was for, not an account: core/auth/secret_store.go:459, core/api/handlers_secrets.go:78")),
	)
	return d
}()

var secretEntryCodec = model.Codec[model.SecretEntry]{
	Base: func(e *model.SecretEntry) *model.BaseFields { return &e.BaseFields },
	Encode: func(e model.SecretEntry) (model.Record, error) {
		return model.Record{
			"scope": encTenant(e.Scope), "name": e.Name,
			"value_sealed": e.ValueSealed, "value_hint": e.Hint, "description": e.Description,
			"last_used_at": encOptTS(e.LastUse.At), "last_used_kind": encOptStr(e.LastUse.Kind),
			"last_used_person": encOptID(e.LastUse.Person), "last_used_session": encOptStr(e.LastUse.Session),
		}, nil
	},
	Decode: func(b model.BaseFields, r model.Record) (model.SecretEntry, error) {
		at, err := decOptTS(r, "last_used_at")
		if err != nil {
			return model.SecretEntry{}, err
		}
		return model.SecretEntry{BaseFields: b, Scope: decTenant(r, "scope"), Name: r.String("name"),
			ValueSealed: r.String("value_sealed"), Hint: r.String("value_hint"),
			Description: r.String("description"),
			LastUse: model.SecretLastUse{At: at, Kind: r.String("last_used_kind"),
				Person: decID(r, "last_used_person"), Session: r.String("last_used_session")}}, nil
	},
}

// RecordSecretUse writes ONLY the four last-use columns of the secret entry id. Like
// RecordAPITokenUse it leaves version and updated_at alone: a use changes nothing
// about the secret, so it neither shows as an edit nor conflicts with one. The caller
// writes the record's entry of the use in the same transaction.
func (a *authScope) RecordSecretUse(ctx context.Context, id model.ID, use model.SecretLastUse) error {
	if a.ts.readOnly {
		return store.ErrReadOnly
	}
	if id.IsZero() || use.At == nil {
		return store.ErrNotFound
	}
	repo := a.ts.repo(secretEntryDescriptorV34)
	if err := repo.noteWrite(id); err != nil {
		return err
	}
	query := fmt.Sprintf("UPDATE %s SET last_used_at = ?, last_used_kind = ?, last_used_person = ?, last_used_session = ? WHERE id = ? AND tenant_id = ?%s",
		repo.relation(), repo.softDeleteClause())
	repo.guard(query)
	result, err := a.ts.tx.ExecContext(ctx, a.ts.s.dia.Rebind(query),
		use.At.String(), encOptStr(use.Kind), encOptID(use.Person), encOptStr(use.Session), id.String(), a.ts.tenant.String())
	if err != nil {
		return mapWriteErr(err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return store.ErrNotFound
	}
	return a.countSecretUse(ctx, id, use)
}

// secretUseTallyDescriptor keeps, in place, how many times each consumer has used each
// secret: one row per secret and consumer (a session, or a kind of use and its consumer),
// with the first use, the last use and the number of uses. Core v35 creates it, with its
// tenant isolation guard, on every database, fresh or existing (coreSecretUseTallyMigration);
// v2 and v21 do not render it (secretUseTallyRelation). The person is evidence of what happened, like last_used_person: it
// grants nothing, so a person's retirement keeps it (model.ClassEvidence).
var secretUseTallyDescriptor = model.EntityDescriptor{
	Kind:  "core.secret_use_tally",
	Table: "secret_use_tallies",
	Fields: []model.FieldSpec{
		pdecl(indexedField("secret_id", model.KindUUID, false),
			model.None("the id of a secret entry, not an account: core/model/secret.go:50")),
		pdecl(indexedField("scope", model.KindUUID, false),
			model.None("the tenant scope the secret is sealed under: core/auth/secret_store.go:182, core/auth/secret_store.go:258")),
		pdecl(field("secret_name", model.KindText, false),
			model.None("a secret name checked by the name validator: core/auth/secret_store.go:174")),
		pdecl(field("use_key", model.KindText, false),
			model.None("the id of a session, or a kind of use and its consumer, not an account: core/internal/store/sqlstore/secretcatalog.go:1")),
		pdecl(field("person", model.KindUUID, true),
			model.Ref(model.EncodeUserID, model.ClassEvidence)),
		pdecl(field("session", model.KindText, true),
			model.None("the id of the session a use was for, not an account: core/auth/secret_store.go:459, core/api/handlers_secrets.go:78")),
		pdecl(field("kind", model.KindText, false),
			model.None("the kind of a recorded use, a fixed word: core/auth/secret_use.go:34")),
		pdecl(field("via", model.KindText, true),
			model.None("the consumer a use outside a session names, an MCP server, a repository or a connector, not an account: core/auth/secret_use.go:34")),
		field("first_used_at", model.KindTimestamp, false),
		field("last_used_at", model.KindTimestamp, false),
		field("uses", model.KindInt, false),
	},
	Indexes: []model.IndexSpec{
		{Name: "secret_use_tallies_secret_key_uniq", Columns: []string{"tenant_id", "secret_id", "use_key"}, Unique: true},
		{Name: "secret_use_tallies_person", Columns: []string{"tenant_id", "person"}},
	},
}

var secretUseTallyCodec = model.Codec[model.SecretUseTally]{
	Base: func(e *model.SecretUseTally) *model.BaseFields { return &e.BaseFields },
	Encode: func(e model.SecretUseTally) (model.Record, error) {
		return model.Record{
			"secret_id": e.Secret.String(), "scope": encTenant(e.Scope), "secret_name": e.Name, "use_key": e.Key,
			"person": encOptID(e.Person), "session": encOptStr(e.Session), "kind": e.Kind, "via": encOptStr(e.Via),
			"first_used_at": encTS(e.FirstAt), "last_used_at": encTS(e.LastAt), "uses": e.Uses,
		}, nil
	},
	Decode: func(b model.BaseFields, r model.Record) (model.SecretUseTally, error) {
		first, err := decTS(r, "first_used_at")
		if err != nil {
			return model.SecretUseTally{}, err
		}
		last, err := decTS(r, "last_used_at")
		if err != nil {
			return model.SecretUseTally{}, err
		}
		return model.SecretUseTally{BaseFields: b, Secret: decID(r, "secret_id"), Scope: decTenant(r, "scope"), Name: r.String("secret_name"),
			Key: r.String("use_key"), Person: decID(r, "person"), Session: r.String("session"),
			Kind: r.String("kind"), Via: r.String("via"), FirstAt: first, LastAt: last, Uses: r.Int("uses")}, nil
	},
}

// secretUseTallyRelation reports whether kind is the tally relation, which v2 and v21 keep
// out of their historical DDL.
func secretUseTallyRelation(kind model.Kind) bool {
	return kind == secretUseTallyDescriptor.Kind
}

// secretUseKeyOf is the consumer a use is counted under: its session, or, outside one, its
// kind and the consumer it names.
func secretUseKeyOf(use model.SecretLastUse) string {
	if use.Session != "" {
		return "session:" + use.Session
	}
	return "use:" + use.Kind + ":" + use.Via
}

// countSecretUse counts one use of the secret id in its consumer's tally, in the same
// transaction as the last use it follows: the row is created with its first use and counted
// in place after, so every use is counted and none adds a row.
func (a *authScope) countSecretUse(ctx context.Context, id model.ID, use model.SecretLastUse) error {
	repo := a.ts.repo(secretUseTallyDescriptor)
	key := secretUseKeyOf(use)
	query := fmt.Sprintf("UPDATE %s SET uses = uses + 1, last_used_at = ? WHERE tenant_id = ? AND secret_id = ? AND use_key = ?%s",
		repo.relation(), repo.softDeleteClause())
	repo.guard(query)
	result, err := a.ts.tx.ExecContext(ctx, a.ts.s.dia.Rebind(query), use.At.String(), a.ts.tenant.String(), id.String(), key)
	if err != nil {
		return mapWriteErr(err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows > 0 {
		return nil
	}
	secret, err := a.Secrets().Get(ctx, id)
	if err != nil {
		return err
	}
	_, err = newTypedRepo(repo, secretUseTallyCodec).Create(ctx, model.SecretUseTally{
		Secret: id, Scope: secret.Scope, Name: secret.Name, Key: key, Person: use.Person, Session: use.Session,
		Kind: use.Kind, Via: use.Via, FirstAt: *use.At, LastAt: *use.At, Uses: 1,
	})
	return err
}

// SecretUseTallies lists the tallies of the secret id: one per consumer that used it.
func (a *authScope) SecretUseTallies(ctx context.Context, id model.ID) ([]model.SecretUseTally, error) {
	return a.secretUseTallies(ctx, "secret_id", id, nil)
}

// PersonSecretUseTallies lists the tallies of the uses made for a person, across the secrets
// of one scope: a person's uses in another organization are not read through this one.
func (a *authScope) PersonSecretUseTallies(ctx context.Context, person model.ID, scope model.TenantID) ([]model.SecretUseTally, error) {
	return a.secretUseTallies(ctx, "person", person, &model.Filter{Column: "scope", Op: model.OpEq, Value: scope.String()})
}

func (a *authScope) secretUseTallies(ctx context.Context, column string, id model.ID, and *model.Filter) ([]model.SecretUseTally, error) {
	if id.IsZero() {
		return nil, nil
	}
	repo := newTypedRepo(a.ts.repo(secretUseTallyDescriptor), secretUseTallyCodec)
	filters := []model.Filter{{Column: column, Op: model.OpEq, Value: id.String()}}
	if and != nil {
		filters = append(filters, *and)
	}
	var out []model.SecretUseTally
	cursor := ""
	for {
		page, next, err := repo.List(ctx, model.Query{Filters: filters, Limit: 500, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if !next.HasMore {
			return out, nil
		}
		cursor = next.Cursor
	}
}
