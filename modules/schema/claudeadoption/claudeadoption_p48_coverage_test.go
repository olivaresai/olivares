// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package claudeadoption

import (
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

type p48ClaudeAdoptionFakeRegistry struct {
	descriptors []model.EntityDescriptor
	failAt      int
	failErr     error
}

func (f *p48ClaudeAdoptionFakeRegistry) Register(d model.EntityDescriptor) error {
	if f.failAt > 0 && len(f.descriptors)+1 == f.failAt {
		return f.failErr
	}
	f.descriptors = append(f.descriptors, d)
	return nil
}

func (f *p48ClaudeAdoptionFakeRegistry) Migrations(string, fs.FS) error { return nil }
func (f *p48ClaudeAdoptionFakeRegistry) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}
func (f *p48ClaudeAdoptionFakeRegistry) WorkspaceInitializer(store.WorkspaceInitializer) error {
	return nil
}
func (f *p48ClaudeAdoptionFakeRegistry) RolloutControl(store.RolloutControl) error { return nil }

func TestRegisterDeclaresBothAdoptionEntitiesP48(t *testing.T) {
	reg := &p48ClaudeAdoptionFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	if len(reg.descriptors) != 2 {
		t.Fatalf("registered %d entities, want 2", len(reg.descriptors))
	}

	metric := reg.descriptors[0]
	if metric.Kind != AdoptionMetricKind || metric.Table != AdoptionMetricTable {
		t.Errorf("descriptor[0] = (%q, %q), want (%q, %q)", metric.Kind, metric.Table, AdoptionMetricKind, AdoptionMetricTable)
	}
	if len(metric.Fields) != 15 {
		t.Errorf("AdoptionMetricKind field count = %d, want 15", len(metric.Fields))
	}

	check := reg.descriptors[1]
	if check.Kind != AdoptionDiscrepancyCheckKind || check.Table != AdoptionDiscrepancyCheckTable {
		t.Errorf("descriptor[1] = (%q, %q), want (%q, %q)", check.Kind, check.Table, AdoptionDiscrepancyCheckKind, AdoptionDiscrepancyCheckTable)
	}
	if len(check.Fields) != 3 {
		t.Errorf("AdoptionDiscrepancyCheckKind field count = %d, want 3", len(check.Fields))
	}
}

func TestRegisterPrincipalDeclarationsAndReservedColumnsP48(t *testing.T) {
	reg := &p48ClaudeAdoptionFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	for _, d := range reg.descriptors {
		if len(d.Table) > 40 {
			t.Errorf("table %q exceeds 40-char cap (len=%d)", d.Table, len(d.Table))
		}
		seen := make(map[string]struct{}, len(d.Fields))
		for _, f := range d.Fields {
			if model.IsReservedColumn(f.Name) {
				t.Errorf("descriptor %q declares reserved base column %q", d.Kind, f.Name)
			}
			if _, dup := seen[f.Name]; dup {
				t.Errorf("descriptor %q declares duplicate field %q", d.Kind, f.Name)
			}
			seen[f.Name] = struct{}{}
			switch f.Kind {
			case model.KindText, model.KindJSON, model.KindBytes, model.KindUUID:
				if f.Principal == nil {
					t.Errorf("descriptor %q field %q (%s) missing Principal declaration", d.Kind, f.Name, f.Kind)
				}
			}
		}
	}
}

func TestRegisterUniqueIndexesLeadWithTenantIDP48(t *testing.T) {
	reg := &p48ClaudeAdoptionFakeRegistry{}
	if err := Register(reg); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	wantIndexes := []struct {
		name string
		cols []string
	}{
		{name: "adoption_metric_uniq", cols: []string{model.ColTenantID, ColNK}},
		{name: "adoption_discrepancy_check_uniq", cols: []string{model.ColTenantID, ColCheckDay}},
	}

	for i, w := range wantIndexes {
		d := reg.descriptors[i]
		if len(d.Indexes) != 1 {
			t.Fatalf("descriptor %q has %d indexes, want 1", d.Kind, len(d.Indexes))
		}
		idx := d.Indexes[0]
		if !idx.Unique || idx.Name != w.name {
			t.Errorf("descriptor %q index = %+v, want unique %q", d.Kind, idx, w.name)
		}
		if len(idx.Columns) != len(w.cols) || idx.Columns[0] != w.cols[0] || idx.Columns[1] != w.cols[1] {
			t.Errorf("descriptor %q index columns = %v, want %v", d.Kind, idx.Columns, w.cols)
		}
	}
}

func TestRegisterErrorPropagationAndShortCircuitP48(t *testing.T) {
	sentinel := errors.New("adoption registration failed")
	for _, failAt := range []int{1, 2} {
		reg := &p48ClaudeAdoptionFakeRegistry{failAt: failAt, failErr: sentinel}
		err := Register(reg)
		if !errors.Is(err, sentinel) {
			t.Fatalf("failAt=%d: err = %v, want sentinel", failAt, err)
		}
		if len(reg.descriptors) != failAt-1 {
			t.Fatalf("failAt=%d: registered %d descriptors, want %d", failAt, len(reg.descriptors), failAt-1)
		}
	}
}

func TestDiscrepancyVerdictSummaryJSONRoundTripAndConcurrentRegisterP48(t *testing.T) {
	in := DiscrepancyVerdictSummary{
		Day:           "2026-12-14",
		Material:      true,
		MaterialCount: 2,
		MetricCount:   5,
		WorstMetric:   "tokens.input",
		WorstRatio:    0.42,
		Severity:      sdkmodel.SeverityHigh,
		Directions:    map[string]int{"observed_gt_official": 2},
		Thresholds: DiscrepancySummary{
			Ratio: 0.25,
			Floor: map[string]int64{"tokens.input": 1000},
		},
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal DiscrepancyVerdictSummary: %v", err)
	}
	var out DiscrepancyVerdictSummary
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal DiscrepancyVerdictSummary: %v", err)
	}
	if out.Day != in.Day || out.Material != in.Material || out.Severity != in.Severity || out.Thresholds.Floor["tokens.input"] != 1000 {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", out, in)
	}

	minimalRaw, err := json.Marshal(DiscrepancyVerdictSummary{Day: "2026-12-14"})
	if err != nil {
		t.Fatalf("marshal minimal summary: %v", err)
	}
	if strings.Contains(string(minimalRaw), `"worst_metric"`) || strings.Contains(string(minimalRaw), `"severity"`) {
		t.Errorf("omitempty fields unexpectedly present: %s", minimalRaw)
	}

	const workers = 6
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reg := &p48ClaudeAdoptionFakeRegistry{}
			if err := Register(reg); err != nil {
				t.Errorf("concurrent Register() error = %v", err)
			}
			if len(reg.descriptors) != 2 {
				t.Errorf("concurrent Register() got %d descriptors, want 2", len(reg.descriptors))
			}
		}()
	}
	wg.Wait()
}
