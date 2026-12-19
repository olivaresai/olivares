// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package model

import (
	"strings"
	"testing"
)

func p15ValidInheritedPair() (EntityDescriptor, EntityDescriptor) {
	parent := EntityDescriptor{
		Kind: "demo.parent",
		WorkspaceLineage: WorkspaceLineageSpec{
			Column:   "workspace_id",
			Encoding: WorkspaceLineageID,
			Unset:    WorkspaceUnsetMeansDefault,
		},
		Fields: []FieldSpec{
			{Name: "workspace_id", Kind: KindUUID},
			{Name: "parent_ref", Kind: KindText},
		},
		Indexes: []IndexSpec{
			{Name: "parent_ref_uq", Columns: []string{ColTenantID, "parent_ref"}, Unique: true},
		},
	}
	child := EntityDescriptor{
		Kind:       "demo.child",
		AppendOnly: true,
		WorkspaceInheritedRead: WorkspaceInheritedReadSpec{
			ParentKind:   "demo.parent",
			ParentColumn: "parent_ref",
			Column:       "parent_ref",
		},
		Fields: []FieldSpec{
			{Name: "parent_ref", Kind: KindText},
		},
	}
	return child, parent
}

func TestWorkspaceInheritedReadSpecDeclaredP15(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		spec WorkspaceInheritedReadSpec
		want bool
	}{
		{"empty", WorkspaceInheritedReadSpec{}, false},
		{"only parent kind", WorkspaceInheritedReadSpec{ParentKind: "demo.parent"}, true},
		{"only parent column", WorkspaceInheritedReadSpec{ParentColumn: "ref"}, true},
		{"only child column", WorkspaceInheritedReadSpec{Column: "ref"}, true},
		{"complete", WorkspaceInheritedReadSpec{ParentKind: "demo.parent", ParentColumn: "ref", Column: "ref"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.spec.Declared(); got != tc.want {
				t.Fatalf("Declared() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestValidateInheritedWorkspaceReadValidAndErrorPathsP15(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(child, parent *EntityDescriptor)
		wantErr string
	}{
		{
			name: "undeclared is allowed",
			mutate: func(child, _ *EntityDescriptor) {
				child.WorkspaceInheritedRead = WorkspaceInheritedReadSpec{}
			},
		},
		{
			name: "valid text reference",
		},
		{
			name: "valid uuid reference",
			mutate: func(child, parent *EntityDescriptor) {
				parent.Fields[1].Kind = KindUUID
				child.Fields[0].Kind = KindUUID
			},
		},
		{
			name: "valid slug lineage on text workspace column",
			mutate: func(_, parent *EntityDescriptor) {
				parent.WorkspaceLineage.Encoding = WorkspaceLineageSlug
				parent.Fields[0].Kind = KindText
			},
		},
		{
			name: "child not append-only",
			mutate: func(child, _ *EntityDescriptor) {
				child.AppendOnly = false
			},
			wantErr: "append-only child",
		},
		{
			name: "child soft-delete",
			mutate: func(child, _ *EntityDescriptor) {
				child.SoftDelete = true
			},
			wantErr: "append-only child",
		},
		{
			name: "child confined read-only",
			mutate: func(child, _ *EntityDescriptor) {
				child.WorkspaceConfinedReadOnly = true
			},
			wantErr: "append-only child",
		},
		{
			name: "child also has direct lineage",
			mutate: func(child, _ *EntityDescriptor) {
				child.WorkspaceLineage = WorkspaceLineageSpec{Column: "ws"}
			},
			wantErr: "without direct lineage",
		},
		{
			name: "invalid parent kind",
			mutate: func(child, _ *EntityDescriptor) {
				child.WorkspaceInheritedRead.ParentKind = "BadKind"
			},
			wantErr: "distinct registered parent",
		},
		{
			name: "parent kind mismatch",
			mutate: func(child, _ *EntityDescriptor) {
				child.WorkspaceInheritedRead.ParentKind = "demo.other"
			},
			wantErr: "distinct registered parent",
		},
		{
			name: "self parent rejected",
			mutate: func(child, parent *EntityDescriptor) {
				parent.Kind = child.Kind
				child.WorkspaceInheritedRead.ParentKind = child.Kind
			},
			wantErr: "distinct registered parent",
		},
		{
			name: "cross namespace rejected",
			mutate: func(child, parent *EntityDescriptor) {
				parent.Kind = "other.parent"
				child.WorkspaceInheritedRead.ParentKind = "other.parent"
			},
			wantErr: "same namespace",
		},
		{
			name: "reserved parent column rejected",
			mutate: func(child, _ *EntityDescriptor) {
				child.WorkspaceInheritedRead.ParentColumn = ColID
			},
			wantErr: "explicit reference columns",
		},
		{
			name: "invalid child column identifier rejected",
			mutate: func(child, _ *EntityDescriptor) {
				child.WorkspaceInheritedRead.Column = "1bad"
			},
			wantErr: "explicit reference columns",
		},
		{
			name: "parent missing direct lineage",
			mutate: func(_, parent *EntityDescriptor) {
				parent.WorkspaceLineage = WorkspaceLineageSpec{}
			},
			wantErr: "direct workspace lineage",
		},
		{
			name: "parent invalid lineage encoding",
			mutate: func(_, parent *EntityDescriptor) {
				parent.WorkspaceLineage.Encoding = "unknown"
			},
			wantErr: "direct workspace lineage",
		},
		{
			name: "parent invalid lineage unset",
			mutate: func(_, parent *EntityDescriptor) {
				parent.WorkspaceLineage.Unset = "unknown"
			},
			wantErr: "direct workspace lineage",
		},
		{
			name: "parent cannot itself inherit",
			mutate: func(_, parent *EntityDescriptor) {
				parent.WorkspaceInheritedRead = WorkspaceInheritedReadSpec{ParentKind: "demo.grand"}
			},
			wantErr: "direct workspace lineage",
		},
		{
			name: "nullable child ref rejected",
			mutate: func(child, _ *EntityDescriptor) {
				child.Fields[0].Nullable = true
			},
			wantErr: "non-null, readable reference columns",
		},
		{
			name: "redacted parent ref rejected",
			mutate: func(_, parent *EntityDescriptor) {
				parent.Fields[1].Redact = true
			},
			wantErr: "non-null, readable reference columns",
		},
		{
			name: "mismatched ref column kinds rejected",
			mutate: func(child, _ *EntityDescriptor) {
				child.Fields[0].Kind = KindUUID
			},
			wantErr: "non-null, readable reference columns",
		},
		{
			name: "integer ref column kind rejected",
			mutate: func(child, parent *EntityDescriptor) {
				parent.Fields[1].Kind = KindInt
				child.Fields[0].Kind = KindInt
			},
			wantErr: "non-null, readable reference columns",
		},
		{
			name: "slug encoding with uuid workspace column rejected",
			mutate: func(_, parent *EntityDescriptor) {
				parent.WorkspaceLineage.Encoding = WorkspaceLineageSlug
				parent.Fields[0].Kind = KindUUID
			},
			wantErr: "parent workspace column is invalid",
		},
		{
			name: "redacted parent workspace column rejected",
			mutate: func(_, parent *EntityDescriptor) {
				parent.Fields[0].Redact = true
			},
			wantErr: "parent workspace column is invalid",
		},
		{
			name: "missing unique tenant index on parent rejected",
			mutate: func(_, parent *EntityDescriptor) {
				parent.Indexes = []IndexSpec{
					{Name: "non_unique", Columns: []string{ColTenantID, "parent_ref"}, Unique: false},
				}
			},
			wantErr: "unique within its tenant",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			child, parent := p15ValidInheritedPair()
			if tc.mutate != nil {
				tc.mutate(&child, &parent)
			}
			err := ValidateInheritedWorkspaceRead(child, parent)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestLineageEpochKindAndIsLineageEpochKindP15(t *testing.T) {
	t.Parallel()

	relations := []Kind{
		"core.session",
		"core.agent",
		"core.resource",
		"core.workspace",
		"core.agent_group",
		"core.agent_group_member",
	}
	for _, rel := range relations {
		epoch, ok := LineageEpochKind(rel)
		if !ok {
			t.Fatalf("LineageEpochKind(%q) = false, want true", rel)
		}
		if epoch != rel+"_lineage_epoch" {
			t.Fatalf("LineageEpochKind(%q) = %q, want %q", rel, epoch, rel+"_lineage_epoch")
		}
		if !IsLineageEpochKind(epoch) {
			t.Fatalf("IsLineageEpochKind(%q) = false, want true", epoch)
		}
		if IsLineageEpochKind(rel) {
			t.Fatalf("IsLineageEpochKind(%q) = true, want false for non-epoch kind", rel)
		}
	}

	for _, bad := range []Kind{"", "core.user", "demo.session", "core.session_lineage_epoch"} {
		if got, ok := LineageEpochKind(bad); ok || got != "" {
			t.Fatalf("LineageEpochKind(%q) = (%q, %v), want (\"\", false)", bad, got, ok)
		}
	}
	if IsLineageEpochKind("core.unknown_lineage_epoch") || IsLineageEpochKind("") {
		t.Fatalf("IsLineageEpochKind accepted unknown kind")
	}
}

func TestLineageAndLeaseFenceSpecsP15(t *testing.T) {
	t.Parallel()

	if (OwnerLineageSpec{}).Declared() {
		t.Fatalf("empty OwnerLineageSpec must not be declared")
	}
	if !(OwnerLineageSpec{Column: "owner_id"}).Declared() {
		t.Fatalf("non-empty OwnerLineageSpec must be declared")
	}
	if !OwnerLineageUserID.ValidEncoding() || !OwnerLineageUserActor.ValidEncoding() || OwnerLineageEncoding("other").ValidEncoding() {
		t.Fatalf("unexpected OwnerLineageEncoding.ValidEncoding result")
	}

	if (WorkspaceLineageSpec{}).Declared() {
		t.Fatalf("empty WorkspaceLineageSpec must not be declared")
	}
	if !(WorkspaceLineageSpec{Column: "workspace_id"}).Declared() {
		t.Fatalf("non-empty WorkspaceLineageSpec must be declared")
	}
	if !WorkspaceLineageID.ValidEncoding() || !WorkspaceLineageSlug.ValidEncoding() || WorkspaceLineageEncoding("bad").ValidEncoding() {
		t.Fatalf("unexpected WorkspaceLineageEncoding.ValidEncoding result")
	}
	if !WorkspaceUnsetMeansDefault.ValidUnset() || !WorkspaceUnsetHidden.ValidUnset() || WorkspaceUnsetSemantics("bad").ValidUnset() {
		t.Fatalf("unexpected WorkspaceUnsetSemantics.ValidUnset result")
	}

	leaseCases := []struct {
		name string
		spec AuthorizationLeaseFenceSpec
		want bool
	}{
		{"empty", AuthorizationLeaseFenceSpec{}, false},
		{"subject", AuthorizationLeaseFenceSpec{SubjectColumn: "sub"}, true},
		{"fence", AuthorizationLeaseFenceSpec{FenceColumn: "fence"}, true},
		{"state", AuthorizationLeaseFenceSpec{StateColumn: "state"}, true},
		{"active", AuthorizationLeaseFenceSpec{ActiveValue: "active"}, true},
		{"deadline", AuthorizationLeaseFenceSpec{DeadlineColumn: "deadline"}, true},
	}
	for _, tc := range leaseCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.spec.Declared(); got != tc.want {
				t.Fatalf("Declared() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAccessScopingConstantsAndReservedColumnsP15(t *testing.T) {
	t.Parallel()

	if DefaultWorkspaceSlug != "default" {
		t.Fatalf("DefaultWorkspaceSlug = %q, want default", DefaultWorkspaceSlug)
	}
	if ACMETokenSecret != "server/acme-dns-token" || ACMESecretPrefix != "server/acme-dns/" {
		t.Fatalf("unexpected ACME secret constants: %q / %q", ACMETokenSecret, ACMESecretPrefix)
	}
	if Outgoing != "outgoing" || Incoming != "incoming" || Both != "both" {
		t.Fatalf("unexpected Direction constants")
	}
	if DriftUnusedGrant != "unused_grant" || DriftViolation != "violation" {
		t.Fatalf("unexpected DriftKind constants")
	}

	for _, col := range []string{ColID, ColTenantID, ColCreatedAt, ColUpdatedAt, ColVersion, ColDeletedAt} {
		if !IsReservedColumn(col) {
			t.Fatalf("IsReservedColumn(%q) = false, want true", col)
		}
	}
	for _, col := range []string{"", "workspace_id", "name", "ID"} {
		if IsReservedColumn(col) {
			t.Fatalf("IsReservedColumn(%q) = true, want false", col)
		}
	}
}
