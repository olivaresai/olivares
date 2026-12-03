// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/license"
)

// A secret that agents use carries an optional label, what it is for in words a
// person reads ("Invoices service"), shown wherever the secret is listed. The store name
// stays the secret's identity. The label is optional and additive: a registration that
// does not name it keeps the stored one, an empty one removes it, and one that is not a
// short line of text is refused.
func TestSessionSecretLabel(t *testing.T) {
	f := newSecretFixture(t, license.EditionEngineer)
	register := func(body map[string]any) resp {
		t.Helper()
		body["secret"], body["env"], body["host"] = "env/facturas", "FACTURAS_TOKEN", secretHost
		return f.do("PUT", secretsPath, f.admin, body)
	}
	label := func(r resp) any { return r.body["label"] }

	// Registered with no label, as every client before the field does: none is answered.
	first := register(map[string]any{})
	id, _ := first.body["id"].(string)
	if first.code != http.StatusOK || id == "" {
		t.Fatalf("register = %d %s", first.code, first.raw)
	}
	if _, has := first.body["label"]; has {
		t.Errorf("a registration with no label answers one: %s", first.raw)
	}

	if r := register(map[string]any{"label": "  Invoices service  "}); r.code != http.StatusOK || label(r) != "Invoices service" || r.body["id"] != id {
		t.Fatalf("register with a label = %d %s, want the trimmed label on the same secret", r.code, r.raw)
	}
	// It is shown wherever the secret is listed: the administrator's list and read, and
	// the list of the person it was granted to.
	if r := f.grant(id, "user", f.ivan); r.code != http.StatusOK || label(r) != "Invoices service" {
		t.Fatalf("grant = %d %s, want the label in the answer", r.code, r.raw)
	}
	for who, token := range map[string]string{"the administrator": f.admin, "the person it was granted to": f.ivanToken} {
		list := f.do("GET", secretsPath, token, nil)
		items, _ := list.body["items"].([]any)
		if list.code != http.StatusOK || len(items) != 1 || items[0].(map[string]any)["label"] != "Invoices service" {
			t.Errorf("%s lists the secrets = %d %s, want the one secret with its label", who, list.code, list.raw)
		}
		if one := f.do("GET", secretsPath+"/"+id, token, nil); one.code != http.StatusOK || label(one) != "Invoices service" || one.body["secret"] != "env/facturas" {
			t.Errorf("%s reads the secret = %d %s, want its label and its store name", who, one.code, one.raw)
		}
	}
	// A registration that does not name the label keeps it, and the grant with it.
	if r := register(map[string]any{}); r.code != http.StatusOK || label(r) != "Invoices service" {
		t.Errorf("registering again with no label = %d %s, want the stored label kept", r.code, r.raw)
	}
	if got := f.grantedTo(f.ivanToken); len(got) != 1 {
		t.Errorf("after registering again a launch of Ivan's is given %d secrets, want the one granted", len(got))
	}
	// A label that is not one short line is refused, and changes nothing.
	for what, bad := range map[string]string{"a label of 121 characters": strings.Repeat("a", 121), "a label of two lines": "Invoices\nservice", "a label with a control character": "Invoices\x00service"} {
		if r := register(map[string]any{"label": bad}); r.code != http.StatusBadRequest || !strings.Contains(r.raw, "label is what the secret is for") {
			t.Errorf("%s = %d %s, want 400 with the label's rule", what, r.code, r.raw)
		}
	}
	if one := f.do("GET", secretsPath+"/"+id, f.admin, nil); label(one) != "Invoices service" {
		t.Errorf("after the refused labels the secret reads %s, want its label unchanged", one.raw)
	}
	// 120 characters are a label; an empty one removes it.
	if r := register(map[string]any{"label": strings.Repeat("a", 120)}); r.code != http.StatusOK || label(r) != strings.Repeat("a", 120) {
		t.Errorf("a label of 120 characters = %d %s, want it stored", r.code, r.raw)
	}
	r := register(map[string]any{"label": ""})
	if _, has := r.body["label"]; r.code != http.StatusOK || has {
		t.Errorf("an empty label = %d %s, want the label removed", r.code, r.raw)
	}
}
