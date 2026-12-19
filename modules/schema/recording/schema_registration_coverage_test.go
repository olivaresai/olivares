// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package recording

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type b8RecordingRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int // 1-based call index to fail; 0 means never fail
	failErr     error
}

func (r *b8RecordingRegistry) Register(d model.EntityDescriptor) error {
	call := len(r.descriptors) + 1
	if r.failAt > 0 && call == r.failAt {
		return r.failErr
	}
	r.descriptors = append(r.descriptors, d)
	return nil
}

func (r *b8RecordingRegistry) Migrations(string, fs.FS) error { return nil }

func (r *b8RecordingRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}

func (r *b8RecordingRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }

func (r *b8RecordingRegistry) RolloutControl(store.RolloutControl) error { return nil }

func TestRegisterAllRecordingSchemasCoverage(t *testing.T) {
	t.Parallel()
	reg := &b8RecordingRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}

	wantTables := map[model.Kind]string{
		SessionKind: SessionTable,
		FrameKind:   FrameTable,
		ConfigKind:  ConfigTable,
	}

	if len(reg.descriptors) != len(wantTables) {
		t.Fatalf("registered %d descriptors, want %d", len(reg.descriptors), len(wantTables))
	}

	wantUniqueIndexes := map[model.Kind]string{
		SessionKind: "recording_session_open_uniq",
		FrameKind:   "recording_frame_idx_uniq",
		ConfigKind:  "recording_config_uniq",
	}

	seen := make(map[model.Kind]bool, len(wantTables))
	for _, d := range reg.descriptors {
		wantTable, ok := wantTables[d.Kind]
		if !ok {
			t.Errorf("unexpected descriptor kind %q", d.Kind)
			continue
		}
		if d.Table != wantTable {
			t.Errorf("kind %q table = %q, want %q", d.Kind, d.Table, wantTable)
		}
		if len(d.Table) > 40 {
			t.Errorf("kind %q table %q exceeds 40-char cap (%d)", d.Kind, d.Table, len(d.Table))
		}
		if d.Kind == SessionKind {
			if d.Preservation != model.PreservationMaterial {
				t.Errorf("SessionKind Preservation = %v, want %v", d.Preservation, model.PreservationMaterial)
			}
			if d.PreservesMaterialOnUpdate == nil {
				t.Errorf("SessionKind PreservesMaterialOnUpdate is nil")
			}
		}
		wantAppendOnly := d.Kind == FrameKind
		if d.AppendOnly != wantAppendOnly {
			t.Errorf("kind %q AppendOnly = %v, want %v", d.Kind, d.AppendOnly, wantAppendOnly)
		}
		if len(d.Fields) == 0 {
			t.Errorf("kind %q declared zero fields", d.Kind)
		}
		for _, f := range d.Fields {
			switch f.Kind {
			case model.KindText, model.KindJSON, model.KindUUID:
				if f.Principal == nil {
					t.Errorf("kind %q field %q (%v) missing Principal declaration", d.Kind, f.Name, f.Kind)
				}
			}
		}
		if len(d.Indexes) != 1 || !d.Indexes[0].Unique || d.Indexes[0].Name != wantUniqueIndexes[d.Kind] {
			t.Errorf("kind %q indexes = %+v, want single unique index %q", d.Kind, d.Indexes, wantUniqueIndexes[d.Kind])
		} else if len(d.Indexes[0].Columns) == 0 || d.Indexes[0].Columns[0] != model.ColTenantID {
			t.Errorf("unique index %q on %q does not lead with %q: %v", d.Indexes[0].Name, d.Table, model.ColTenantID, d.Indexes[0].Columns)
		}
		seen[d.Kind] = true
	}
	if len(seen) != len(wantTables) {
		t.Errorf("seen %d distinct kinds, want %d", len(seen), len(wantTables))
	}
}

func TestPreservesSessionMaterialCoverage(t *testing.T) {
	t.Parallel()

	base := func() model.Record {
		return model.Record{
			ColSubjectUser: "user-1",
			ColSubjectKind: "user",
			ColSubject:     "user:user-1",
			ColCred:        "cred-1",
			ColWritten:     int64(1),
		}
	}

	cases := []struct {
		name string
		old  func() model.Record
		next func() model.Record
		want bool
	}{
		{
			name: "advancing counters without summary preserves material",
			old:  base,
			next: func() model.Record {
				r := base()
				r[ColWritten] = int64(5)
				r[ColAnchorSeq] = int64(10)
				return r
			},
			want: true,
		},
		{
			name: "first summary added preserves material",
			old:  base,
			next: func() model.Record {
				r := base()
				r[ColSummary] = "session summary"
				r[ColSummaryMeta] = `{"derived":true}`
				return r
			},
			want: true,
		},
		{
			name: "existing summary unchanged while counters advance preserves material",
			old: func() model.Record {
				r := base()
				r[ColSummary] = "session summary"
				r[ColSummaryMeta] = `{"derived":true}`
				return r
			},
			next: func() model.Record {
				r := base()
				r[ColSummary] = "session summary"
				r[ColSummaryMeta] = `{"derived":true}`
				r[ColSealSeq] = int64(99)
				return r
			},
			want: true,
		},
		{
			name: "modifying existing summary fails preservation",
			old: func() model.Record {
				r := base()
				r[ColSummary] = "original summary"
				r[ColSummaryMeta] = `{"derived":true}`
				return r
			},
			next: func() model.Record {
				r := base()
				r[ColSummary] = "rewritten summary"
				r[ColSummaryMeta] = `{"derived":true}`
				return r
			},
			want: false,
		},
		{
			name: "modifying existing summary metadata fails preservation",
			old: func() model.Record {
				r := base()
				r[ColSummary] = "original summary"
				r[ColSummaryMeta] = `{"derived":true,"source":"a"}`
				return r
			},
			next: func() model.Record {
				r := base()
				r[ColSummary] = "original summary"
				r[ColSummaryMeta] = `{"derived":true,"source":"b"}`
				return r
			},
			want: false,
		},
		{
			name: "clearing existing summary fails preservation",
			old: func() model.Record {
				r := base()
				r[ColSummary] = "original summary"
				return r
			},
			next: base,
			want: false,
		},
		{
			name: "changing summary meta when only meta was set fails preservation",
			old: func() model.Record {
				r := base()
				r[ColSummaryMeta] = `{"derived":true}`
				return r
			},
			next: func() model.Record {
				r := base()
				r[ColSummaryMeta] = `{"derived":false}`
				return r
			},
			want: false,
		},
		{
			name: "changing subject user fails preservation",
			old:  base,
			next: func() model.Record {
				r := base()
				r[ColSubjectUser] = "user-2"
				return r
			},
			want: false,
		},
		{
			name: "changing subject kind fails preservation",
			old:  base,
			next: func() model.Record {
				r := base()
				r[ColSubjectKind] = "token"
				return r
			},
			want: false,
		},
		{
			name: "changing subject fails preservation",
			old:  base,
			next: func() model.Record {
				r := base()
				r[ColSubject] = "user:user-2"
				return r
			},
			want: false,
		},
		{
			name: "changing credential fails preservation",
			old:  base,
			next: func() model.Record {
				r := base()
				r[ColCred] = "cred-2"
				return r
			},
			want: false,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := preservesSessionMaterial(tc.old(), tc.next()); got != tc.want {
				t.Errorf("preservesSessionMaterial() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRegisterRecordingErrorPropagationCoverage(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("register recording failed")

	for failAt := 1; failAt <= 3; failAt++ {
		reg := &b8RecordingRegistry{failAt: failAt, failErr: sentinel}
		if err := Register(reg); !errors.Is(err, sentinel) {
			t.Errorf("Register(failAt=%d) = %v, want %v", failAt, err, sentinel)
		}
	}
}
