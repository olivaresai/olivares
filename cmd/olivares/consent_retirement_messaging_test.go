// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The messaging estate is the consent estate with the communication kernel
// activated the way an operator activates it. Deliveries, audience arcs and
// handoffs are written by the product routes that write them; a decision
// request, which no route creates, is written through the guarded store seam
// over a product-created work item and channel.

// wantNames fails unless the row id of kind is stored in T and its column names
// user, reading the column's full declaration as the step that retires the row
// reads it (namesThrough).
func (e *consentEstate) wantNames(t *testing.T, kind model.Kind, column string, id, user model.ID) {
	t.Helper()
	ctx := context.Background()
	account := e.aliasesOf(t, user)
	named, found := false, false
	var stored any
	if err := e.eng.store.View(ctx, e.tT, func(sc store.Scope) error {
		repo, err := sc.Ext(kind)
		if err != nil {
			return err
		}
		var decl *model.ColumnDecl
		for _, f := range repo.Descriptor().Fields {
			if f.Name == column {
				decl = f.Principal
			}
		}
		if decl == nil || !decl.Counted() {
			return fmt.Errorf("%s.%s declares no counted reference", kind, column)
		}
		rec, err := repo.Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		stored = rec[column]
		named, err = namesThrough(decl, rec, column, account)
		return err
	}); err != nil {
		t.Fatalf("read the %s row: %v", kind, err)
	}
	if !found {
		t.Fatalf("the %s row %s is not stored", kind, id)
	}
	if !named {
		t.Fatalf("the %s row %s does not name %s through %s, which holds %v", kind, id, user, column, stored)
	}
}

// accountAliases are the values a stored reference may name an account by.
type accountAliases struct {
	id                model.ID
	email, externalID string
	credentials       []model.ID
}

// aliasesOf reads the aliases of user from its account record.
func (e *consentEstate) aliasesOf(t *testing.T, user model.ID) accountAliases {
	t.Helper()
	ctx := context.Background()
	a := accountAliases{id: user}
	if err := e.eng.store.AuthView(ctx, func(as store.AuthScope) error {
		u, err := as.Users().Get(ctx, user)
		if err != nil {
			return err
		}
		a.email, a.externalID = u.Email, u.ExternalID
		q := model.Query{Filters: []model.Filter{{Column: "user_id", Op: model.OpEq, Value: user.String()}}, Limit: 500}
		for {
			sessions, page, err := as.Sessions().List(ctx, q)
			if err != nil {
				return err
			}
			for _, session := range sessions {
				a.credentials = append(a.credentials, session.ID)
			}
			if !page.HasMore || page.Cursor == "" {
				break
			}
			q.Cursor = page.Cursor
		}
		q.Cursor = ""
		for {
			tokens, page, err := as.Tokens().List(ctx, q)
			if err != nil {
				return err
			}
			for _, token := range tokens {
				a.credentials = append(a.credentials, token.ID)
			}
			if !page.HasMore || page.Cursor == "" {
				break
			}
			q.Cursor = page.Cursor
		}
		return nil
	}); err != nil {
		t.Fatalf("read the aliases of %s: %v", user, err)
	}
	return a
}

// namesThrough reports whether the value of column in rec names the account
// under decl, read the way the retirement steps read it. A union is read by the
// variant its discriminator selects. An external-id reference names the account
// whose roster external id it holds, as the governance step compares it. A
// scanned text names the account through one of its aliases. Every other
// reference is resolved by the store's own reader.
func namesThrough(decl *model.ColumnDecl, rec model.Record, column string, a accountAliases) (bool, error) {
	switch {
	case decl.Form == model.FormUnion:
		kind := rec.String(decl.Discriminator)
		variant, ok := decl.Kinds.Variant(kind)
		if !ok {
			return false, fmt.Errorf("%s selects the %q variant, which no kind table knows", decl.Discriminator, kind)
		}
		return namesThrough(variant, model.Record{column: rec[column]}, column, a)
	case decl.Form == model.FormScan:
		return textNamesAccount(rec.String(column), a), nil
	case decl.Form == model.FormRef && decl.Encoding == model.EncodeExternalID:
		ref := strings.TrimSpace(rec.String(column))
		return ref != "" && ref == a.externalID, nil
	}
	ids, err := decl.CountedUserIDs(rec, column)
	if err != nil || slices.Contains(ids, a.id) {
		return slices.Contains(ids, a.id), err
	}
	for _, credential := range decl.CountedCredentialIDs(rec, column) {
		if slices.Contains(a.credentials, credential) {
			return true, nil
		}
	}
	return false, nil
}

// textNamesAccount reports whether untyped text names the account, as the
// retirement steps match such text: the canonical id wherever it appears, in any
// case, and the email, in any case, or the external id, each as a whole token.
func textNamesAccount(text string, a accountAliases) bool {
	lower := strings.ToLower(text)
	if strings.Contains(lower, strings.ToLower(a.id.String())) {
		return true
	}
	return (a.email != "" && containsToken(lower, strings.ToLower(a.email))) ||
		(a.externalID != "" && containsToken(text, a.externalID))
}

// containsToken reports whether needle occurs in hay not run together with a
// neighboring identifier character.
func containsToken(hay, needle string) bool {
	for i := 0; ; {
		j := strings.Index(hay[i:], needle)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(needle)
		if !tokenChar(hay, start-1) && !tokenChar(hay, end) {
			return true
		}
		i = start + 1
	}
}

// tokenChar reports whether s[i] exists and would run together with an alias.
func tokenChar(s string, i int) bool {
	if i < 0 || i >= len(s) {
		return false
	}
	c := s[i]
	return c == '_' || c == '-' || c == '.' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
