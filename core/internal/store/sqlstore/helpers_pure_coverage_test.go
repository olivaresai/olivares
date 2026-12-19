// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestAuditFactsOf(t *testing.T) {
	exactMax := strings.Repeat("r", auditFactMaxLen)
	overMax := strings.Repeat("x", auditFactMaxLen+1)

	cases := []struct {
		name   string
		meta   string
		want   store.AuditFacts
		wantOK bool
	}{
		{name: "invalid json", meta: "{bad", wantOK: false},
		{name: "empty object", meta: "{}", wantOK: false},
		{name: "non-string fields", meta: `{"decision":42,"rule":true}`, wantOK: false},
		{name: "whitespace only", meta: `{"decision":"   ","rule_name":"\t"}`, wantOK: false},
		{
			name:   "decision and rule_name override rule",
			meta:   `{"decision":" deny ","rule_name":" policy-a ","rule":"policy-b"}`,
			want:   store.AuditFacts{Decision: "deny", Rule: "policy-a"},
			wantOK: true,
		},
		{
			name:   "fallback to rule when rule_name missing",
			meta:   `{"rule":" fallback-rule "}`,
			want:   store.AuditFacts{Rule: "fallback-rule"},
			wantOK: true,
		},
		{
			name:   "exact max length accepted",
			meta:   `{"decision":"allow","rule_name":"` + exactMax + `"}`,
			want:   store.AuditFacts{Decision: "allow", Rule: exactMax},
			wantOK: true,
		},
		{
			name:   "over max length dropped",
			meta:   `{"decision":"` + overMax + `","rule_name":"` + overMax + `"}`,
			wantOK: false,
		},
	}
	for _, tc := range cases {
		got, ok := auditFactsOf(tc.meta)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("%s: auditFactsOf() = (%+v, %v), want (%+v, %v)", tc.name, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestTreeMoveCycles(t *testing.T) {
	cases := []struct {
		name       string
		curPath    string
		parentPath string
		want       bool
	}{
		{name: "self", curPath: "/a/b", parentPath: "/a/b", want: true},
		{name: "direct child", curPath: "/a/b", parentPath: "/a/b/c", want: true},
		{name: "deep descendant", curPath: "/a/b", parentPath: "/a/b/c/d/e", want: true},
		{name: "sibling sharing prefix", curPath: "/a/b", parentPath: "/a/bc", want: false},
		{name: "ancestor", curPath: "/a/b/c", parentPath: "/a", want: false},
		{name: "unrelated branch", curPath: "/a/b", parentPath: "/x/y", want: false},
	}
	for _, tc := range cases {
		if got := treeMoveCycles(tc.curPath, tc.parentPath); got != tc.want {
			t.Errorf("%s: treeMoveCycles(%q, %q) = %v, want %v", tc.name, tc.curPath, tc.parentPath, got, tc.want)
		}
	}
}

func TestRefusalTallyRelationAndCodec(t *testing.T) {
	if !refusalTallyRelation(refusalTallyDescriptor.Kind) {
		t.Fatalf("refusalTallyRelation(%q) = false, want true", refusalTallyDescriptor.Kind)
	}
	if refusalTallyRelation("core.other") {
		t.Fatal("refusalTallyRelation(core.other) = true, want false")
	}

	base := model.BaseFields{ID: model.NewID(), Version: 3}
	in := model.RefusalTally{
		BaseFields:   base,
		Point:        "inference_proxy",
		Day:          "2026-12-15",
		Organization: model.TenantID(model.NewID()),
		Refusals:     17,
	}
	if gotBase := refusalTallyCodec.Base(&in); gotBase != &in.BaseFields {
		t.Fatal("refusalTallyCodec.Base did not return pointer to embedded BaseFields")
	}
	rec, err := refusalTallyCodec.Encode(in)
	if err != nil {
		t.Fatalf("Encode() error = %v", err)
	}
	out, err := refusalTallyCodec.Decode(base, rec)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if out != in {
		t.Fatalf("Decode(Encode(in)) = %+v, want %+v", out, in)
	}
}
