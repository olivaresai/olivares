// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/olivaresai/olivares/core/store"
)

// auditFactMaxLen bounds a fact the list names: a decision is a word and a rule a
// short name; a longer value is not one of them and is not named.
const auditFactMaxLen = 200

// auditFactsBatch bounds the sequences one statement asks for.
const auditFactsBatch = 500

// AuditFacts implements store.AuditFactReader: the decision and the rule of each
// given event of this scope's tenant, read from the stored canonical metadata.
func (a *auditLog) AuditFacts(ctx context.Context, seqs []int64) (map[int64]store.AuditFacts, error) {
	out := map[int64]store.AuditFacts{}
	for len(seqs) > 0 {
		batch := seqs[:min(len(seqs), auditFactsBatch)]
		seqs = seqs[len(batch):]
		args := make([]any, 0, len(batch)+1)
		args = append(args, a.tenant.String())
		marks := make([]string, 0, len(batch))
		for _, seq := range batch {
			args = append(args, seq)
			marks = append(marks, "?")
		}
		q := a.dia.Rebind("SELECT seq, meta FROM " + a.relation(auditTable) +
			" WHERE tenant_id = ? AND seq IN (" + strings.Join(marks, ", ") + ")")
		rows, err := a.tx.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var seq int64
			var meta string
			if err := rows.Scan(&seq, &meta); err != nil {
				rows.Close()
				return nil, err
			}
			if facts, ok := auditFactsOf(meta); ok {
				out[seq] = facts
			}
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// auditFactsOf reads the two facts out of one canonical metadata string. A
// string that does not parse, or names neither, gives none.
func auditFactsOf(meta string) (store.AuditFacts, bool) {
	var m map[string]any
	if err := json.Unmarshal([]byte(meta), &m); err != nil {
		return store.AuditFacts{}, false
	}
	fact := func(key string) string {
		v, _ := m[key].(string)
		v = strings.TrimSpace(v)
		if len(v) > auditFactMaxLen {
			return ""
		}
		return v
	}
	facts := store.AuditFacts{Decision: fact("decision"), Rule: fact("rule_name")}
	if facts.Rule == "" {
		facts.Rule = fact("rule")
	}
	return facts, facts.Decision != "" || facts.Rule != ""
}

var _ store.AuditFactReader = (*auditLog)(nil)
