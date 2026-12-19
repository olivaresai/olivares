// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package skills

import (
	"encoding/json"
	"errors"
	"io/fs"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p48SkillsFakeRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int
	failErr     error
}

func (f *p48SkillsFakeRegistry) Register(d model.EntityDescriptor) error {
	if f.failAt > 0 && len(f.descriptors)+1 == f.failAt {
		return f.failErr
	}
	f.descriptors = append(f.descriptors, d)
	return nil
}

func (f *p48SkillsFakeRegistry) Migrations(string, fs.FS) error { return nil }
func (f *p48SkillsFakeRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (f *p48SkillsFakeRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }
func (f *p48SkillsFakeRegistry) RolloutControl(store.RolloutControl) error             { return nil }

func TestRegisterDeclaresFourSkillsEntitiesP48(t *testing.T) {
	reg := &p48SkillsFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	want := []struct {
		kind       model.Kind
		table      string
		appendOnly bool
	}{
		{PackKind, "skills_pack", false},
		{RevisionKind, "skills_revision", true},
		{ReceiptKind, "skills_import_receipt", false},
		{AssignmentKind, "skills_assignment", false},
		{ProposalKind, ProposalTable, false},
	}

	if len(reg.descriptors) != len(want) {
		t.Fatalf("registered %d entities, want %d", len(reg.descriptors), len(want))
	}
	for i, w := range want {
		got := reg.descriptors[i]
		if got.Kind != w.kind || got.Table != w.table {
			t.Errorf("descriptor[%d] = (%q, %q), want (%q, %q)", i, got.Kind, got.Table, w.kind, w.table)
		}
		if got.AppendOnly != w.appendOnly {
			t.Errorf("descriptor %q AppendOnly = %v, want %v", got.Kind, got.AppendOnly, w.appendOnly)
		}
		if len(got.Table) > 40 {
			t.Errorf("table %q exceeds 40-char cap (len=%d)", got.Table, len(got.Table))
		}
		seenFields := make(map[string]struct{}, len(got.Fields))
		for _, f := range got.Fields {
			if model.IsReservedColumn(f.Name) {
				t.Errorf("descriptor %q declares reserved column %q", got.Kind, f.Name)
			}
			if _, dup := seenFields[f.Name]; dup {
				t.Errorf("descriptor %q declares duplicate field %q", got.Kind, f.Name)
			}
			seenFields[f.Name] = struct{}{}
			switch f.Kind {
			case model.KindText, model.KindJSON, model.KindBytes, model.KindUUID:
				if f.Principal == nil {
					t.Errorf("descriptor %q field %q missing Principal declaration", got.Kind, f.Name)
				}
			}
		}
	}
}

func TestRegisterWorkspaceLineageAndConfinementP48(t *testing.T) {
	reg := &p48SkillsFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	byKind := make(map[model.Kind]model.EntityDescriptor, len(reg.descriptors))
	for _, d := range reg.descriptors {
		byKind[d.Kind] = d
	}

	for _, kind := range []model.Kind{PackKind, RevisionKind} {
		d := byKind[kind]
		if d.WorkspaceLineage.Column != "workspace_id" ||
			d.WorkspaceLineage.Encoding != model.WorkspaceLineageID ||
			d.WorkspaceLineage.Unset != model.WorkspaceUnsetMeansDefault {
			t.Errorf("%q WorkspaceLineage = %+v, want workspace_id/ID/UnsetMeansDefault", kind, d.WorkspaceLineage)
		}
		if !d.WorkspaceConfinedReadOnly {
			t.Errorf("%q WorkspaceConfinedReadOnly = false, want true", kind)
		}
	}

	assign := byKind[AssignmentKind]
	if assign.WorkspaceLineage.Column != "workspace_id" ||
		assign.WorkspaceLineage.Encoding != model.WorkspaceLineageID ||
		assign.WorkspaceLineage.Unset != model.WorkspaceUnsetHidden {
		t.Errorf("AssignmentKind WorkspaceLineage = %+v, want workspace_id/ID/UnsetHidden", assign.WorkspaceLineage)
	}
	if assign.WorkspaceConfinedReadOnly {
		t.Errorf("AssignmentKind WorkspaceConfinedReadOnly = true, want false")
	}

	receipt := byKind[ReceiptKind]
	if receipt.WorkspaceLineage.Column != "" {
		t.Errorf("ReceiptKind WorkspaceLineage.Column = %q, want empty", receipt.WorkspaceLineage.Column)
	}
}

func TestRegisterUniqueIndexesLeadWithTenantIDP48(t *testing.T) {
	reg := &p48SkillsFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	uniqueCount := 0
	for _, d := range reg.descriptors {
		for _, idx := range d.Indexes {
			if idx.Unique {
				uniqueCount++
				if len(idx.Columns) < 2 || idx.Columns[0] != model.ColTenantID {
					t.Errorf("descriptor %q unique index %q columns = %v, must lead with %q", d.Kind, idx.Name, idx.Columns, model.ColTenantID)
				}
			}
		}
	}
	if uniqueCount != 3 {
		t.Fatalf("found %d unique indexes across skills entities, want 3", uniqueCount)
	}
}

func TestRegisterErrorPropagationAtEveryPositionP48(t *testing.T) {
	sentinel := errors.New("skills registration failed")
	for failAt := 1; failAt <= 4; failAt++ {
		reg := &p48SkillsFakeRegistry{failAt: failAt, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("failAt=%d: err = %v, want sentinel", failAt, err)
		}
		if len(reg.descriptors) != failAt-1 {
			t.Fatalf("failAt=%d: registered %d descriptors, want %d", failAt, len(reg.descriptors), failAt-1)
		}
	}
}

func TestInternalShapeJSONContractsAndConcurrentRegisterP48(t *testing.T) {
	rev := revisionShape{
		ID:             "rev-1",
		PackID:         "pack-1",
		Number:         2,
		Source:         sourceShape{Kind: "git", Origin: "https://example.com/skills.git", SourceDigest: "sha256:abc", PublisherVerified: true},
		ManifestDigest: "sha256:def",
		Manifest:       []fileEntryShape{{Path: "SKILL.md", Size: 128, Mode: 0o644, Digest: "sha256:123"}},
		Members: []memberShape{{
			Name:          "lint-check",
			Directory:     "lint-check",
			Description:   "Checks style rules",
			Metadata:      map[string]string{"owner": "platform"},
			SkillDigest:   "sha256:456",
			ContentDigest: "sha256:789",
			Extensions:    []string{},
			Scripts:       []string{},
		}},
		Validator: "v1",
		CreatedBy: "user:alice",
		CreatedAt: "2026-01-01T00:00:00Z",
	}
	raw, err := json.Marshal(rev)
	if err != nil {
		t.Fatalf("marshal revisionShape: %v", err)
	}
	var decoded revisionShape
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal revisionShape: %v", err)
	}
	if decoded.ID != rev.ID || decoded.Number != rev.Number || len(decoded.Members) != 1 || decoded.Members[0].Name != "lint-check" {
		t.Fatalf("revisionShape round-trip mismatch: %+v", decoded)
	}

	const workers = 6
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reg := &p48SkillsFakeRegistry{}
			if err := Register(reg); err != nil {
				t.Errorf("concurrent Register() error = %v", err)
			}
			if len(reg.descriptors) != 5 {
				t.Errorf("concurrent Register() got %d descriptors, want 5", len(reg.descriptors))
			}
		}()
	}
	wg.Wait()
}
