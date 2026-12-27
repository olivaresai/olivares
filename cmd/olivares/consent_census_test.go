// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

// The census is computed from the composition's own registry: every descriptor
// the store opened with, every kind table the writers accept. None of these
// cases counts columns against a number; each walks what is registered.

// censusFixtureParticipant has the shape of a work participant: a kind and a
// ref that names an account when the kind is "user".
type censusFixtureParticipant struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}

// censusFixtureEscalate is a step config that holds a participant under a field
// name no declared step config uses.
type censusFixtureEscalate struct {
	Assignee censusFixtureParticipant `json:"assignee"`
	Reason   string                   `json:"reason"`
}

// censusFixtureRaw is a variant with an opaque leaf nothing maps.
type censusFixtureRaw struct {
	Extra json.RawMessage `json:"extra"`
}

// censusFixtureDoc is a typed document with one leaf left unclassified.
type censusFixtureDoc struct {
	Owner censusFixtureParticipant `json:"owner"`
	Note  string                   `json:"note"`
}

// censusFixtureKinds is a writer's kind table, for the fixtures.
type censusFixtureKinds map[string]*model.ColumnDecl

func (k censusFixtureKinds) Kinds() []string {
	out := make([]string, 0, len(k))
	for name := range k {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func (k censusFixtureKinds) Variant(kind string) (*model.ColumnDecl, bool) {
	v, ok := k[kind]
	return v, ok
}

var censusFixtureParticipantLeaves = model.TypeLeaves(censusFixtureParticipant{},
	model.Leaf("kind", model.None("a closed participant kind: workflow_graph.go:283")),
	model.Leaf("ref", model.KindRef("kind", "")),
)

// censusFixtureDescriptor is a one-column descriptor declared as decl.
func censusFixtureDescriptor(kind model.Kind, sqlKind model.SQLKind, decl *model.ColumnDecl) model.EntityDescriptor {
	return model.EntityDescriptor{
		Kind: kind, Table: strings.ReplaceAll(string(kind), ".", "_"),
		Fields: []model.FieldSpec{
			{Name: "kind", Kind: model.KindText, Principal: model.None("the fixture's discriminator: consent_census_test.go:1")},
			{Name: "doc", Kind: sqlKind, Principal: decl},
		},
	}
}

// TestEveryColumnIsDeclaredAndEveryLeafClassified is the completeness check of
// the census over the composition's registry, with the fixtures that must fail
// it.
func TestEveryColumnIsDeclaredAndEveryLeafClassified(t *testing.T) {
	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		if e.eng.census == nil {
			t.Fatal("the composed store exposes no census")
		}
		descriptors := e.eng.census.CensusDescriptors()
		if len(descriptors) == 0 {
			t.Fatal("the composed store's registry is empty")
		}
		for _, d := range descriptors {
			for _, defect := range d.PrincipalDefects() {
				t.Error(defect)
			}
		}

		if unread := unreadCounted(t, e.eng.census); len(unread) != 0 {
			t.Errorf("counted columns without retirement readers: %v", unread)
		}

		// The policy kinds the writers accept are declared, each with a class.
		policies := censusFixtureDescriptor("fixture.policies", model.KindJSON, model.Union("kind", model.PolicyKinds))
		for _, defect := range policies.PrincipalDefects() {
			t.Errorf("policy-kind registry: %v", defect)
		}
		if _, ok := model.PolicyKinds.Variant("guardrail"); ok {
			t.Errorf("the policy-kind registry accepts an unregistered kind")
		}

		// The revision content is a union over the revision writer's surfaces, and
		// an unlisted surface has no variant.
		var content *model.ColumnDecl
		for _, d := range descriptors {
			if d.Kind == "governance.policy_revision" {
				for _, f := range d.Fields {
					if f.Name == "content" {
						content = f.Principal
					}
				}
			}
		}
		if content == nil || content.Form != model.FormUnion || content.Kinds == nil {
			t.Errorf("the policy revision content is not declared as a union over the surface registry")
		} else if _, ok := content.Kinds.Variant("future-surface"); ok {
			t.Errorf("the surface registry has a variant for an unlisted surface")
		}
	})

	fixtures := []struct {
		name string
		desc model.EntityDescriptor
	}{
		{"an undeclared JSON column", censusFixtureDescriptor("fixture.undeclared", model.KindJSON, nil)},
		{"a new unclassified leaf", censusFixtureDescriptor("fixture.leaf", model.KindJSON,
			model.Nested(censusFixtureDoc{}, model.ClassObligation, censusFixtureParticipantLeaves))},
		{"a new step kind holding a participant under a new field name, with no class",
			censusFixtureDescriptor("fixture.steps", model.KindJSON, model.Union("kind", censusFixtureKinds{
				"work-escalate": model.Nested(censusFixtureEscalate{}, "", censusFixtureParticipantLeaves,
					model.Leaf("reason", model.None("rendered text: consent_census_test.go:1"))),
			}))},
		{"a variant with an unmapped raw leaf", censusFixtureDescriptor("fixture.raw", model.KindJSON,
			model.Union("kind", censusFixtureKinds{"raw": model.Nested(censusFixtureRaw{}, model.ClassObligation)}))},
		{"a None that cites no lines", censusFixtureDescriptor("fixture.none", model.KindText, model.None("no user"))},
	}
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			if defects := fx.desc.PrincipalDefects(); len(defects) == 0 {
				t.Errorf("the census accepts %s", fx.name)
			}
		})
	}
}

// censusAnchors are counted rows the design names; each must be declared
// counted. They anchor the walk; the walk itself covers every declaration.
var censusAnchors = []string{
	"governance.scoped_grant.subject_ref",
	"governance.policy_revision.content",
	"governance.nhi_lifecycle.sponsor_ref",
	"sourcescope.binding.scope_ref",
	"skills.assignment.target_id",
	"models.model_access.subject_ref",
	"orchestration.workflow.steps",
	"orchestration.workflow_run.steps",
	"orchestration.schedule.owner_user_ref",
	"eventing.subscription.owner_actor",
	"core.policy.spec",
}

// TestEveryCountedColumnHasAReader: every counted declaration is covered by
// exactly one module the composition declares, and every declared module has a
// step. A build that declares a module it does not carry (a licensed build
// without the add-on that holds its reader) has no step for it: that is allowed
// when a contribution declares the module by its store's presence, or when the
// census names it as its absent reader and the composition proves its declared
// refusal.
func TestEveryCountedColumnHasAReader(t *testing.T) {
	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		if e.eng.census == nil {
			t.Fatal("the composed store exposes no census")
		}
		readiness := e.eng.census.CompositionReadiness()
		if !readiness.Ready() {
			assertEditionAbsenceProofReadiness(t, e, readiness)
		}
		coverage := map[string][]string{}
		for _, name := range modulesWithoutAStep(e.eng.declared, readiness, censusContributions()) {
			t.Errorf("declared module %s has no retirement step", name)
		}
		for _, m := range e.eng.declared {
			for _, c := range m.covers {
				coverage[c] = append(coverage[c], m.name)
			}
		}
		counted := map[string]bool{}
		retirement := map[string]bool{}
		for _, d := range readerCensusDescriptors(t, e.eng.census) {
			for _, col := range d.CountedColumns() {
				counted[string(d.Kind)+"."+col] = true
			}
			for _, col := range append(d.CountedColumns(), d.ContentColumns()...) {
				key := string(d.Kind) + "." + col
				if retirement[key] {
					continue
				}
				retirement[key] = true
				if len(coverage[key]) != 1 {
					t.Errorf("retirement column %s is covered by %v, want exactly one declared module", key, coverage[key])
				}
			}
		}
		for key, modules := range coverage {
			if !retirement[key] {
				t.Errorf("declared module %v covers %s, which is neither counted nor declared content", modules, key)
			}
		}
		for _, key := range censusAnchors {
			if !counted[key] {
				t.Errorf("%s is not declared counted", key)
			}
		}
	})
}

// modulesWithoutAStep names the declared modules that have no retirement step
// and no reason to lack one: a module the census names as an absent reader, or
// one a contribution declares by its store's presence, has none.
func modulesWithoutAStep(declared []declaredModule, r store.Readiness, contributions []store.CompositionContribution) []string {
	byPresence := map[string]bool{}
	for _, c := range contributions {
		for _, p := range c.Presence {
			byPresence[p.Module] = true
		}
	}
	var missing []string
	for _, m := range declared {
		if m.step == nil && !censusNamesAbsentReader(r, m.name) && !byPresence[m.name] {
			missing = append(missing, m.name)
		}
	}
	return missing
}

// TestAModuleDeclaredByPresenceNeedsNoRetirementStep: a licensed build without
// the add-on that holds a module's reader declares that module by its store's
// presence, so its census opens ready and the retirement pump looks for the
// store where it lives. That module needs no step; a module declared without a
// presence or an absent-reader cause still does.
func TestAModuleDeclaredByPresenceNeedsNoRetirementStep(t *testing.T) {
	declared := []declaredModule{{name: "synthetic"}}
	byPresence := []store.CompositionContribution{{Edition: "synthetic", Modules: []string{"synthetic"},
		Presence: []store.OutsidePresence{{Module: "synthetic", SQLiteFile: "synthetic/synthetic.db", PostgresSchema: "olivares_synthetic"}}}}
	bare := []store.CompositionContribution{{Edition: "synthetic", Modules: []string{"synthetic"}}}
	absent := store.Readiness{Computed: true, Causes: []string{"synthetic: a module the synthetic edition declares registered no retirement reader"}}
	for _, c := range []struct {
		name          string
		r             store.Readiness
		contributions []store.CompositionContribution
		want          []string
	}{
		{"declared by its store's presence", store.Readiness{Computed: true}, byPresence, nil},
		{"named as an absent reader", absent, bare, nil},
		{"declared with neither", store.Readiness{Computed: true}, bare, []string{"synthetic"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := modulesWithoutAStep(declared, c.r, c.contributions); !slices.Equal(got, c.want) {
				t.Errorf("modules without a step = %v, want %v", got, c.want)
			}
		})
	}
}

// censusNamesAbsentReader reports whether the census is unready because the
// composition declares module without carrying its retirement reader.
func censusNamesAbsentReader(r store.Readiness, module string) bool {
	for _, cause := range r.Causes {
		if strings.HasPrefix(cause, module+": a module the ") && strings.HasSuffix(cause, " declares registered no retirement reader") {
			return true
		}
	}
	return false
}

// TestEveryCompositionIsReadyForAnAbsenceProof: the Community composition opens
// ready, the verdict is computed once at open, and a composition whose writer
// accepts a variant with an unmapped raw leaf opens unready with that cause.
func TestEveryCompositionIsReadyForAnAbsenceProof(t *testing.T) {
	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		if e.eng.census == nil {
			t.Fatal("the composed store exposes no census")
		}
		r := e.eng.census.CompositionReadiness()
		if !r.Ready() {
			assertEditionAbsenceProofReadiness(t, e, r)
		}
		if again := e.eng.census.CompositionReadiness(); again.Ready() != r.Ready() || again.Cause() != r.Cause() {
			t.Errorf("the readiness verdict changed after open")
		}
	})

	t.Run("a fixture composition with an unmapped raw leaf", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		fixture := model.EntityDescriptor{
			Kind: "censusfx.step", Table: "censusfx_step",
			Fields: []model.FieldSpec{
				{Name: "kind", Kind: model.KindText, Principal: model.None("the fixture's discriminator: consent_census_test.go:1")},
				{Name: "config", Kind: model.KindJSON, Principal: model.Union("kind", censusFixtureKinds{
					"raw": model.Nested(censusFixtureRaw{}, model.ClassObligation),
				})},
			},
		}
		st, err := coreengine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"},
			func(reg store.ExtensionRegistry) error { return reg.Register(fixture) })
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = st.Close() }()
		census, ok := st.(store.CompositionCensus)
		if !ok {
			t.Fatal("the store exposes no census")
		}
		r := census.CompositionReadiness()
		if r.Ready() {
			t.Fatal("a composition with an unmapped raw leaf opened ready")
		}
		found := false
		for _, c := range r.Causes {
			if strings.Contains(c, "censusfx.step") {
				found = true
			}
		}
		if !found {
			t.Errorf("the unready verdict does not name the fixture: %v", r.Causes)
		}
	})
}

// openCensus opens a core composition on SQLite with register, and returns its
// store.
func openCensus(t *testing.T, register func(store.ExtensionRegistry) error) store.Store {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	st, err := coreengine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, register)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// openCensusErr opens like openCensus and returns the error a refused declaration gives.
func openCensusErr(t *testing.T, register func(store.ExtensionRegistry) error) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	st, err := coreengine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, register)
	if err == nil {
		_ = st.Close()
	}
	return err
}

// readerCensusDescriptors includes the stores declared outside the registry in
// the same composition whose module readers are checked.
func readerCensusDescriptors(t *testing.T, census store.CompositionCensus) []model.EntityDescriptor {
	t.Helper()
	contributions, ok := census.(store.CompositionContributions)
	if !ok {
		t.Fatal("the composed store exposes no edition contributions")
	}
	descriptors := append([]model.EntityDescriptor(nil), census.CensusDescriptors()...)
	for _, contribution := range contributions.CompositionContributions() {
		descriptors = append(descriptors, contribution.OutsideStores...)
	}
	return descriptors
}

// unreadCounted returns the counted columns of st's composition that no declared
// module reads.
func unreadCounted(t *testing.T, st any) []string {
	t.Helper()
	census, ok := st.(store.CompositionCensus)
	readers, ok2 := st.(store.CompositionReaders)
	if !ok || !ok2 {
		t.Fatal("the store exposes no census")
	}
	read := map[string]bool{}
	for _, cols := range readers.CompositionReaders() {
		for _, c := range cols {
			read[c] = true
		}
	}
	var out []string
	for _, d := range readerCensusDescriptors(t, census) {
		for _, col := range d.CountedColumns() {
			if key := string(d.Kind) + "." + col; !read[key] {
				out = append(out, key)
			}
		}
	}
	return out
}

// censusOutsideStore is a table an edition keeps outside the registry, whose
// owner column is declared as owner.
func censusOutsideStore(owner *model.ColumnDecl) model.EntityDescriptor {
	return model.EntityDescriptor{
		Kind: "synthetic.outside", Table: "synthetic_outside",
		Fields: []model.FieldSpec{
			{Name: "owner_ref", Kind: model.KindText, Principal: owner},
			{Name: "note", Kind: model.KindText, Principal: model.None("rendered prose: consent_census_test.go:1")},
		},
	}
}

// The store's real contribution API carries outside authority columns even
// though CensusDescriptors inventories only the registered core tables.
func TestCountedReaderCensusIncludesEditionOutsideColumns(t *testing.T) {
	for _, read := range []bool{false, true} {
		name := "unread outside authority"
		if read {
			name = "covered outside authority"
		}
		t.Run(name, func(t *testing.T) {
			outside := censusOutsideStore(model.Ref(model.EncodeUserID, model.ClassAuthority))
			outside.Fields = append(outside.Fields, model.FieldSpec{Name: "opaque_payload", Kind: model.KindBytes})
			st := openCensus(t, func(reg store.ExtensionRegistry) error {
				if err := reg.(store.CompositionContributionRegistry).DeclareCompositionContribution(store.CompositionContribution{
					Edition: "synthetic", Modules: []string{"synthetic"}, OutsideStores: []model.EntityDescriptor{outside},
				}); err != nil {
					return err
				}
				if read {
					return reg.(store.CompositionReaderRegistry).DeclareCompositionReader("synthetic", []string{"synthetic.outside.owner_ref"})
				}
				return nil
			})
			unread := false
			for _, column := range unreadCounted(t, st) {
				unread = unread || column == "synthetic.outside.owner_ref"
			}
			if unread == read {
				t.Fatalf("outside authority unread=%v, reader registered=%v", unread, read)
			}
			readiness := st.(store.CompositionCensus).CompositionReadiness()
			for _, cause := range readiness.Causes {
				if strings.Contains(cause, "synthetic.outside.opaque_payload: undeclared") {
					return
				}
			}
			t.Fatalf("counting a known outside authority concealed unknown payloads: %v", readiness.Causes)
		})
	}
}

// TestAnEditionsContributionIsExpectedWhetherOrNotItIsLinked: a composition
// opens ready only when every module an edition declares registered its reader
// and every table the edition keeps outside the registry is declared and read.
// An omitted module, an undeclared outside column or an unread outside reference
// each leave it unready, naming the cause, and a declared module the build does
// not link stays declared, with no step.
func TestAnEditionsContributionIsExpectedWhetherOrNotItIsLinked(t *testing.T) {
	leftover := unreadCounted(t, openCensus(t, nil))
	readiness := func(t *testing.T, c store.CompositionContribution, reads []string) store.Readiness {
		t.Helper()
		st := openCensus(t, func(reg store.ExtensionRegistry) error {
			expected, ok := reg.(store.CompositionContributionRegistry)
			readers, ok2 := reg.(store.CompositionReaderRegistry)
			if !ok || !ok2 {
				t.Fatal("the registry takes no contribution")
			}
			if err := expected.DeclareCompositionContribution(c); err != nil {
				return err
			}
			if len(reads) == 0 {
				return nil
			}
			return readers.DeclareCompositionReader("synthetic", reads)
		})
		return st.(store.CompositionCensus).CompositionReadiness()
	}
	contribution := func(owner *model.ColumnDecl) store.CompositionContribution {
		return store.CompositionContribution{
			Edition: "synthetic", Modules: []string{"synthetic"},
			OutsideStores: []model.EntityDescriptor{censusOutsideStore(owner)},
		}
	}
	counted := model.Ref(model.EncodeUserID, model.ClassAuthority)
	allReads := append(append([]string(nil), leftover...), "synthetic.outside.owner_ref")
	cause := func(r store.Readiness, fragment string) bool {
		for _, c := range r.Causes {
			if strings.Contains(c, fragment) {
				return true
			}
		}
		return false
	}

	if r := readiness(t, contribution(counted), allReads); !r.Ready() {
		t.Fatalf("a complete synthetic contribution opened unready: %v", r.Causes)
	}
	t.Run("the edition's module registered no reader", func(t *testing.T) {
		r := readiness(t, contribution(counted), nil)
		if r.Ready() || !cause(r, "synthetic: a module the synthetic edition declares registered no retirement reader") {
			t.Errorf("an omitted module = %v, want unready naming it", r.Causes)
		}
	})
	t.Run("a module declared by its store's presence needs no reader at boot", func(t *testing.T) {
		// Its absence is proven, or its presence named, when the store is open (core/auth retirement.go).
		byPresence := store.CompositionContribution{Edition: "synthetic", Modules: []string{"synthetic"},
			Presence: []store.OutsidePresence{{Module: "synthetic", SQLiteFile: "synthetic/synthetic.db", PostgresSchema: "olivares_synthetic"}}}
		if r := readiness(t, byPresence, nil); cause(r, "synthetic: a module the synthetic edition declares registered no retirement reader") {
			t.Errorf("a module declared by presence = %v, want no missing-reader cause at boot", r.Causes)
		}
		for name, bad := range map[string]store.OutsidePresence{
			"undeclared module": {Module: "other", SQLiteFile: "synthetic/synthetic.db"},
			"no location":       {Module: "synthetic"},
			"escaping path":     {Module: "synthetic", SQLiteFile: "../synthetic.db"},
			"absolute path":     {Module: "synthetic", SQLiteFile: "/srv/synthetic.db"},
			// The outside-stores directory itself is not a store's file.
			"the directory":         {Module: "synthetic", SQLiteFile: "."},
			"back to the directory": {Module: "synthetic", SQLiteFile: "synthetic/.."},
			// The edition's own entry is one name of the data directory, holding the store's file.
			"an entry that is a path":  {Module: "synthetic", SQLiteEntry: "synthetic/store", SQLiteFile: "synthetic.db"},
			"an entry that escapes":    {Module: "synthetic", SQLiteEntry: "..", SQLiteFile: "synthetic.db"},
			"the data directory":       {Module: "synthetic", SQLiteEntry: ".", SQLiteFile: "synthetic.db"},
			"an entry with no file":    {Module: "synthetic", SQLiteEntry: "synthetic"},
			"a file escaping an entry": {Module: "synthetic", SQLiteEntry: "synthetic", SQLiteFile: "../olivares.db"},
		} {
			c := byPresence
			c.Presence = []store.OutsidePresence{bad}
			err := openCensusErr(t, func(reg store.ExtensionRegistry) error {
				return reg.(store.CompositionContributionRegistry).DeclareCompositionContribution(c)
			})
			if err == nil || !strings.Contains(err.Error(), "presence") {
				t.Errorf("a presence with %s: open = %v, want refused naming the presence", name, err)
			}
		}
	})
	t.Run("an outside column with no declaration", func(t *testing.T) {
		r := readiness(t, contribution(nil), leftover)
		if r.Ready() || !cause(r, "synthetic.outside") {
			t.Errorf("an undeclared outside column = %v, want unready naming its table", r.Causes)
		}
	})
	t.Run("an outside reference no module reads", func(t *testing.T) {
		r := readiness(t, contribution(counted), leftover)
		if r.Ready() || !cause(r, "synthetic.outside.owner_ref") {
			t.Errorf("an unread outside reference = %v, want unready naming it", r.Causes)
		}
	})
	t.Run("a declared module the build does not link", func(t *testing.T) {
		declared := declaredModules(moduleSet{}, []store.CompositionContribution{contribution(counted)})
		if len(declared) != 1 || declared[0].name != "synthetic" || declared[0].step != nil {
			t.Fatalf("declared = %+v, want the synthetic module with no step", declared)
		}
		if steps := retirementSteps(declared); len(steps) != 0 {
			t.Errorf("a module with no step contributed %d steps", len(steps))
		}
	})
}

// TestARetirementWithoutADeclaredModulesStepIsIncomplete: a retirement pass
// whose step list lacks the step of a module the composition declares records
// the pass as incomplete, naming the module, and never retires the account.
// A composition whose reader census is already incomplete for a reason of its
// own (a build that declares a module it does not carry) names that reason on
// every pass, so a missing step cannot be told apart there: it proves its
// declared refusal and the case is left to the compositions that are ready.
func TestARetirementWithoutADeclaredModulesStepIsIncomplete(t *testing.T) {
	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		if e.eng.census == nil {
			t.Fatal("the composed store exposes no census")
		}
		if r := e.eng.census.CompositionReadiness(); !r.Ready() {
			assertEditionAbsenceProofReadiness(t, e, r)
			if t.Failed() {
				t.Fatal("the composition did not prove its declared absence-proof refusal")
			}
			t.Skipf("a missing step cannot be told apart from this composition's incomplete reader census: %s", r.Cause())
		}
		user := e.onboard(e.tT, "missing-step@consent.test", "viewer")
		e.deprovision(e.tT, user)
		var partial []declaredModule
		for _, d := range e.pump().modules {
			if d.name != "eventing" {
				partial = append(partial, d)
			}
		}
		worker := &retirementPump{authr: e.pump().authr, modules: partial}
		advancePumpClock(worker)
		if _, err := worker.runOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		rec, found := e.record(user, e.tT)
		if !found || rec.RetirementState != model.RetirementRetiring || !strings.Contains(rec.ModuleResults, "census_incomplete:eventing") {
			t.Errorf("the record after a pass without a declared step = %+v, want retiring with census_incomplete:eventing", rec)
		}
	})
}

// censusCitation is one file:line or file:first-last citation in a None reason.
var censusCitation = regexp.MustCompile(`([A-Za-z0-9_./-]+\.(?:go|sql|ts|tsx|json)):([0-9]+)(?:-([0-9]+))?`)

// noneReasons returns the reasons of every None declaration reachable from d:
// the column's own, and those of every leaf of a Nested value and every variant
// of a Union.
func noneReasons(d *model.ColumnDecl, seen map[*model.ColumnDecl]bool) []string {
	if d == nil || seen[d] {
		return nil
	}
	seen[d] = true
	var out []string
	switch d.Form {
	case model.FormNone:
		out = append(out, d.Reason)
	case model.FormNested:
		var walk func([]model.LeafDecl)
		walk = func(leaves []model.LeafDecl) {
			for _, l := range leaves {
				out = append(out, noneReasons(l.Decl, seen)...)
				walk(l.Leaves)
			}
		}
		walk(d.Leaves)
	case model.FormUnion:
		if d.Kinds != nil {
			for _, k := range d.Kinds.Kinds() {
				v, _ := d.Kinds.Variant(k)
				out = append(out, noneReasons(v, seen)...)
			}
		}
	}
	return out
}

// TestEveryNoneCitesALineThatExists: every file:line a None declaration of the
// composition cites resolves locally, except exact immutable citations whose
// readers moved to Business. Those retain historical custody in
// Community; this tree cannot prove the private readers still exist. The licensed
// build keeps that custody only for four citations into files its overlay replaces
// (overlayReplacedCitations): a line of the version this tree carries may lie past the
// end of the replacement. The same
// holds for the readers of a stand-in's tables when this tree withholds their
// module (withheldReaderCitation), and for the Business access-request reader this tree
// withholds (withheldRequestReaderCitation). Whether
// a reader shows what its reason says is the declaration audit's to judge.
func TestEveryNoneCitesALineThatExists(t *testing.T) {
	// From the package directory the test runs in, not the path the binary was compiled at.
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	lineCounts := map[string][]int{}
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist", "build", ".astro":
				return filepath.SkipDir
			}
			return nil
		}
		if !censusCitation.MatchString(d.Name() + ":1") {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		n := 0
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		for sc.Scan() {
			n++
		}
		rel, _ := filepath.Rel(root, path)
		lineCounts[filepath.ToSlash(rel)] = append(lineCounts[filepath.ToSlash(rel)], n)
		return sc.Err()
	}); err != nil {
		t.Fatalf("walk the repository: %v", err)
	}
	// The exported tree does not carry what the export leaves out. Here, in a tree with the
	// manifest, the same walk is read as the export will read it (exportShips, the export's own
	// selection), so the number of citations the export skips is known before it runs
	// (exportedNoneCitationSkips).
	exported := exportedTree()
	var exportView map[string][]int
	// Only the development tree predicts the Community export: a licensed build's tree is the
	// assembled one, which the export refuses to select from (its top-level entries are not the
	// export's), and its composed census holds the licensed modules' descriptors too, so the
	// Community number does not describe it (the Business distribution).
	if !exported && thisEdition.name == "community" {
		shipped := exportShips(t)
		exportView = make(map[string][]int, len(lineCounts))
		for file, counts := range lineCounts {
			if shipped[file] {
				exportView[file] = counts
			}
		}
	}
	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		if e.eng.census == nil {
			t.Fatal("the composed store exposes no census")
		}
		standIns := standInSchemaPackages(t, root)
		exempt := func(view map[string][]int, kind model.Kind, cited, moved string) bool {
			return withheldReaderCitation(view, standIns, kind, cited) || withheldChannelCitation(view, kind, cited) ||
				withheldRequestReaderCitation(view, kind, cited) ||
				(moved != cited && withheldReaderCitation(view, standIns, kind, moved))
		}
		checked, skipped, predicted := 0, 0, 0
		for _, d := range e.eng.census.CensusDescriptors() {
			for _, f := range d.Fields {
				for _, reason := range noneReasons(f.Principal, map[*model.ColumnDecl]bool{}) {
					for _, m := range censusCitation.FindAllStringSubmatch(reason, -1) {
						first, _ := strconv.Atoi(m[2])
						last := first
						if m[3] != "" {
							last, _ = strconv.Atoi(m[3])
						}
						cited := m[1]
						// This unchanged notify declaration predates its helpers moving up 25 lines.
						// Qualify the real reader; another module's longer helpers.go is no evidence.
						if strings.HasPrefix(string(d.Kind), "notify.") && reason == "a severity label, read only as a severity: helpers.go:286-298, helpers.go:302-305" {
							switch last {
							case 298:
								cited, last = "modules/notify/helpers.go", 273
							case 305:
								cited, last = "modules/notify/helpers.go", 281
							}
						}
						// A reader that moved into withheld glue is withheld with it.
						moved, _ := relocatedCitation(d.Kind, cited, first, last)
						if exportView != nil && !exempt(exportView, d.Kind, cited, moved) && citedFileAbsent(exportView, cited, moved) {
							predicted++
						}
						if exempt(lineCounts, d.Kind, cited, moved) {
							continue
						}
						// Only the exported tree skips a cited file it does not carry, and says so.
						if exported && citedFileAbsent(lineCounts, cited, moved) {
							skipped++
							t.Logf("%s.%s cites %s:%d, which the exported tree does not carry", d.Kind, f.Name, cited, last)
							continue
						}
						checked++
						if !localNoneCitationResolves(lineCounts, d.Kind, cited, first, last) &&
							(orchestrationReadersLinked() || !historicalOrchestrationNoneReason(d.Kind, reason)) &&
							!historicalBusinessNoneCitation(thisEdition.name == "community", d.Kind, reason, m[0]) {
							t.Errorf("%s.%s cites %s:%d, which no file of this repository has", d.Kind, f.Name, cited, last)
						}
					}
				}
			}
		}
		if checked == 0 {
			t.Fatal("no None citation was checked")
		}
		if exported {
			t.Logf("%d None citation(s) name a file the exported tree does not carry", skipped)
			if skipped > exportedNoneCitationSkips {
				t.Errorf("the exported tree skips %d None citation(s); the manifest predicted at most %d (exportedNoneCitationSkips)", skipped, exportedNoneCitationSkips)
			}
		} else if exportView != nil && predicted != exportedNoneCitationSkips {
			t.Errorf("the export will skip %d None citation(s) of files it withholds; exportedNoneCitationSkips says %d: set it to %d", predicted, exportedNoneCitationSkips, predicted)
		}
	})
}

// citedFileAbsent reports whether a citation names a file by its path, and the tree read in
// view carries neither that file nor the one it moved to.
func citedFileAbsent(view map[string][]int, cited, moved string) bool {
	if !strings.Contains(cited, "/") {
		return false
	}
	_, here := view[cited]
	_, movedHere := view[moved]
	return !here && !movedHere
}

// standInSchemaKind finds the kind namespaces a Community stand-in declares.
var standInSchemaKind = regexp.MustCompile(`model\.Kind\s*=\s*"([a-z_]+)\.`)

// standInSchemaPackages maps each kind namespace declared in modules/schema/<pkg>
// to <pkg>, the module whose tables that Community package declares. It reads the
// tree the test runs in.
func standInSchemaPackages(t *testing.T, root string) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, "modules", "schema", "*", "*.go"))
	if err != nil {
		t.Fatalf("glob the schema stand-ins: %v", err)
	}
	out := map[string]string{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name) //nolint:gosec // a path under the repository root
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		for _, m := range standInSchemaKind.FindAllStringSubmatch(string(src), -1) {
			out[m[1]] = filepath.Base(filepath.Dir(name))
		}
	}
	return out
}

// withheldReaderCitation reports a citation whose reader this tree does not carry:
// the kind's tables are declared by a stand-in of modules/<pkg>, the tree has no
// file of modules/<pkg> (the Community export withholds it), and the citation is
// bare, names modules/<pkg>, or names a composition-root file (cmd/olivares/) that this
// tree does not carry either, the module's withheld glue. Where the module is present,
// as in the development tree and in Business, every such citation is checked. A
// citation that names any other path is always checked.
func withheldReaderCitation(lineCounts map[string][]int, standIns map[string]string, kind model.Kind, cited string) bool {
	namespace, _, _ := strings.Cut(string(kind), ".")
	pkg, ok := standIns[namespace]
	if !ok {
		return false
	}
	module := "modules/" + pkg + "/"
	_, carried := lineCounts[cited]
	withheldGlue := strings.HasPrefix(cited, "cmd/olivares/") && !carried
	if strings.Contains(cited, "/") && !strings.HasPrefix(cited, module) && !withheldGlue {
		return false
	}
	for rel := range lineCounts {
		if strings.HasPrefix(rel, module) {
			return false
		}
	}
	return true
}

// withheldChannelCitation reports a citation of a paid sessions service file this
// tree does not carry: the kind is a sessions kind, the citation is bare or names
// modules/sessions/, and its file is one of the channel services
// (modules/sessions/communication*.go and workflow_communication*.go)
// in a tree with no modules/sessions/communication_state.go, one of the work-item
// services (modules/sessions/work_*.go or runtime_work_launch.go, K2) in a tree
// with no modules/sessions/work_state.go, the session template applicator
// (modules/sessions/templateapply.go) in a tree that does not carry it, or
// department standards (modules/sessions/department_standards.go, I8) in a tree
// that does not carry it. The Community export withholds them; their tables stay
// declared in schema.go, runtime_schema.go, communication_schema.go,
// channel_schema.go, work_schema.go and workitem_schema.go. Where the services
// are present, as in the development tree and in licensed builds, every such
// citation is checked.
func withheldChannelCitation(lineCounts map[string][]int, kind model.Kind, cited string) bool {
	namespace, _, _ := strings.Cut(string(kind), ".")
	if namespace != "sessions" {
		return false
	}
	file := strings.TrimPrefix(cited, "modules/sessions/")
	if strings.Contains(file, "/") {
		return false
	}
	var carrier string
	switch {
	case strings.HasPrefix(file, "communication_") || strings.HasPrefix(file, "workflow_communication"):
		carrier = "modules/sessions/communication_state.go"
	case strings.HasPrefix(file, "work_") || file == "runtime_work_launch.go":
		carrier = "modules/sessions/work_state.go"
	case file == "templateapply.go":
		carrier = "modules/sessions/templateapply.go"
	case file == "department_standards.go":
		carrier = "modules/sessions/department_standards.go"
	default:
		return false
	}
	_, carried := lineCounts[carrier]
	return !carried
}

// withheldRequestReaderCitation reports a citation of the Business access-request reader
// (modules/sourcescope/access_request_business.go) in a tree that does not carry
// it: the kind is a sourcescope kind and the citation is that file, bare or named by its path.
// The Community export withholds the file; the tables it reads stay declared in
// modules/sourcescope/schema.go, which the export carries. Where the file is present, as in the
// development tree and in Business, every such citation is checked against its real length.
// Any other file name, or any other kind, is always checked.
func withheldRequestReaderCitation(lineCounts map[string][]int, kind model.Kind, cited string) bool {
	namespace, _, _ := strings.Cut(string(kind), ".")
	const reader = "modules/sourcescope/access_request_business.go"
	if namespace != "sourcescope" || (cited != reader && cited != "access_request_business.go") {
		return false
	}
	_, carried := lineCounts[reader]
	return !carried
}

func TestWithheldRequestReaderCitationOnlyCoversTheAbsentBusinessReader(t *testing.T) {
	absent := map[string][]int{"modules/sourcescope/schema.go": {900}, "modules/sourcescope/access_request.go": {42}}
	present := map[string][]int{"modules/sourcescope/access_request_business.go": {481}}
	for _, c := range []struct {
		lines map[string][]int
		kind  model.Kind
		cited string
		want  bool
	}{
		{absent, "sourcescope.posture_request", "access_request_business.go", true},
		{absent, "sourcescope.posture_request", "modules/sourcescope/access_request_business.go", true},
		{present, "sourcescope.posture_request", "access_request_business.go", false},
		{absent, "sourcescope.posture_request", "access_request.go", false},
		{absent, "sourcescope.posture_request", "access_request_busines.go", false},
		{absent, "sourcescope.posture_request", "modules/consoleviews/access_request_business.go", false},
		{absent, "governance.rule", "access_request_business.go", false},
	} {
		if got := withheldRequestReaderCitation(c.lines, c.kind, c.cited); got != c.want {
			t.Errorf("withheldRequestReaderCitation(%s, %s) = %v, want %v", c.kind, c.cited, got, c.want)
		}
	}
}

func TestWithheldChannelCitationOnlyCoversAbsentChannelServices(t *testing.T) {
	absent := map[string][]int{"modules/sessions/channel_schema.go": {1400}, "modules/sessions/runtime.go": {3000}}
	present := map[string][]int{"modules/sessions/communication_state.go": {8500}}
	workPresent := map[string][]int{"modules/sessions/work_state.go": {700}}
	tplPresent := map[string][]int{"modules/sessions/templateapply.go": {420}}
	deptPresent := map[string][]int{"modules/sessions/department_standards.go": {300}}
	for _, c := range []struct {
		lines map[string][]int
		kind  model.Kind
		cited string
		want  bool
	}{
		{absent, "sessions.channel", "communication_state.go", true},
		{absent, "sessions.handoff", "modules/sessions/communication_handoff_apply.go", true},
		{absent, "sessions.channel", "workflow_communication_ack.go", true},
		{absent, "sessions.channel", "runtime.go", false},
		{absent, "sessions.channel", "cmd/olivares/communicationsealer.go", false},
		{absent, "governance.rule", "communication_state.go", false},
		{present, "sessions.channel", "communication_state.go", false},
		{absent, "sessions.work_item", "work_state.go", true},
		{absent, "sessions.work_event", "modules/sessions/work_outbox_policy.go", true},
		{absent, "sessions.run", "runtime_work_launch.go", true},
		{absent, "sessions.work_item", "workitem_schema.go", false},
		{absent, "governance.rule", "work_state.go", false},
		{absent, "governance.rule", "runtime_work_launch.go", false},
		{workPresent, "sessions.work_item", "work_state.go", false},
		{workPresent, "sessions.run", "runtime_work_launch.go", false},
		{workPresent, "sessions.channel", "communication_state.go", true},
		{present, "sessions.work_item", "work_mutation.go", true},
		{absent, "sessions.template", "templateapply.go", true},
		{absent, "sessions.template", "modules/sessions/templateapply.go", true},
		{tplPresent, "sessions.template", "templateapply.go", false},
		{absent, "governance.rule", "templateapply.go", false},
		{absent, "sessions.run", "department_standards.go", true},
		{absent, "sessions.run", "modules/sessions/department_standards.go", true},
		{deptPresent, "sessions.run", "department_standards.go", false},
		{absent, "governance.rule", "department_standards.go", false},
	} {
		if got := withheldChannelCitation(c.lines, c.kind, c.cited); got != c.want {
			t.Errorf("withheldChannelCitation(%s, %s) = %v, want %v", c.kind, c.cited, got, c.want)
		}
	}
}

func TestWithheldReaderCitationOnlyCoversAnAbsentModule(t *testing.T) {
	standIns := map[string]string{"adoption": "claudeadoption", "health": "health"}
	absent := map[string][]int{"modules/schema/health/schema.go": {213}, "sdk/model/enums.go": {300}}
	present := map[string][]int{"modules/health/ingest.go": {200}}
	for _, c := range []struct {
		lines map[string][]int
		kind  model.Kind
		cited string
		want  bool
	}{
		{absent, "health.check", "ingest.go", true},
		{absent, "health.check", "modules/health/helpers.go", true},
		{absent, "adoption.metric", "aggregate.go", true},
		{absent, "health.check", "sdk/model/enums.go", false},
		{absent, "health.check", "modules/notify/helpers.go", false},
		{present, "health.check", "ingest.go", false},
		{absent, "governance.rule", "ingest.go", false},
		{absent, "health.check", "cmd/olivares/healthglue.go", true},
		{present, "health.check", "cmd/olivares/healthglue.go", false},
		{absent, "governance.rule", "cmd/olivares/healthglue.go", false},
		{map[string][]int{"modules/schema/health/schema.go": {213}, "cmd/olivares/wire.go": {900}}, "health.check", "cmd/olivares/wire.go", false},
	} {
		if got := withheldReaderCitation(c.lines, standIns, c.kind, c.cited); got != c.want {
			t.Errorf("withheldReaderCitation(%s, %s) = %v, want %v", c.kind, c.cited, got, c.want)
		}
	}

	// The replay step key is cited in sessionadapters.go, which Community carries, and
	// now stands in sandbox_enterprise.go, which it does not: the relocated reader is
	// withheld only while modules/sandbox is absent too.
	moved, _ := relocatedCitation("sandbox.output", "cmd/olivares/sessionadapters.go", 206, 211)
	if moved != "cmd/olivares/sandbox_enterprise.go" {
		t.Fatalf("the replay step key relocates to %s", moved)
	}
	sandboxStandIn := map[string]string{"sandbox": "sandbox"}
	community := map[string][]int{"modules/schema/sandbox/schema.go": {217}, "cmd/olivares/sessionadapters.go": {162}}
	if !withheldReaderCitation(community, sandboxStandIn, "sandbox.output", moved) {
		t.Error("the Community tree checks the replay step key in glue it does not carry")
	}
	licensed := map[string][]int{"modules/sandbox/runs.go": {500}, "cmd/olivares/sessionadapters.go": {162}}
	if withheldReaderCitation(licensed, sandboxStandIn, "sandbox.output", moved) {
		t.Error("a tree that carries the sandbox skips the replay step key")
	}
}

// These exact immutable declarations accompanied the reader move to Business.
// Community keeps their historical provenance for export; it cannot verify a
// private reader's current source. Business still resolves the actual citations.
// A new or changed reason is never admitted by this historical inventory.
var historicalOrchestrationNoneReasons = map[string]bool{
	"a canonical timestamp, parsed by canonicalTimestamp: workflow_graph.go:417":                                                                                                                            true,
	"a closed participant kind: workflow_graph.go:358":                                                                                                                                                      true,
	"a closed status, output or attempt value set by the executor: workflow_run.go:65,754":                                                                                                                  true,
	"a closed subject kind, trigger kind or desired status the schedule validator checks: schedules.go:67-69, schedules.go:383":                                                                             true,
	"a closed value set checked by the step validator: workflow_graph.go:358-368,669,685,781":                                                                                                               true,
	"a content digest bounded and compared for integrity: workflow_graph.go:566,784":                                                                                                                        true,
	"a cron expression or event-type reference, hashed into the fire plan, checked against the cron allowlist and bound into the target: schedules.go:128-131, schedules.go:1090-1091, targetbind.go:94-95": true,
	"a field of the schedule as it stood; restore re-validates and re-applies only its status, subject, cadence, interval and grace: revisions.go:274-292, dto.go:229-251":                                  true,
	"a ref, digest, label or state of the module's own governed-effect claim and outbox, compared for replay only: operation.go:189-196, operation.go:207-210, operation.go:276-282, operation.go:297-303":  true,
	"a remote peer, skill or runtime profile, never an account: workflow_graph.go:781-784":                                                                                                                  true,
	"a runtime session id, bounded by validWorkText: workflow_graph.go:627":                                                                                                                                 true,
	"a schedule or workflow name, rendered, searched and hashed into a plan only: dto.go:236, search.go:40, workflow.go:46-55":                                                                              true,
	"a spent approval id, the schedule it activated or the plan hash it was bound to: routinepolicy.go:684-685":                                                                                             true,
	"a step kind, refused unless stepConfigs has it: workflow_graph.go:878":                                                                                                                                 true,
	"a step ref or slug, matched by stepRefPattern: workflow_graph.go:183":                                                                                                                                  true,
	"a workflow or work-item id, status, plan hash, approval id or pause reason of a run: workflow_run.go:834-836, workflow_run.go:1668-1670, workflow_run.go:1721":                                         true,
	"an id of a non-principal row, parsed by canonicalConfigID: workflow_graph.go:373":                                                                                                                      true,
	"an id, timestamp or ref of the run's own work, recorded by the executor: workflow_run.go:1508-1512,1556-1567":                                                                                          true,
	"an op, schedule id, plan hash, approval id, gate or op status, dispatch ref, detail digest or short result of the decision ledger, rendered only: schedules.go:158-172, dto.go:271-288":                true,
	"an opaque credential-binding handle, parsed as such: modules/orchestration/workflow_work_run.go:20":                                                                                                    true,
	"an opaque target-binding fingerprint and key id: workflow_run.go:782-783":                                                                                                                              true,
	"an operator-facing status line, clamped and rendered only: workflow_run.go:1558":                                                                                                                       true,
	"create, update or restore: revisions.go:42-44, revisions.go:328":                                                                                                                                       true,
	"operator prose, bounded and rendered only: workflow.go:51, workflow.go:323":                                                                                                                            true,
	"operator text, bounded by validWorkText and rendered only: workflow_graph.go:378":                                                                                                                      true,
	"the agent, swarm or workflow a schedule or decision governs; subject kinds are agent, swarm or workflow only: schedules.go:67, schedules.go:383, workflow_run.go:1680":                                 true,
	"the caller's actor kind, recorded beside its actor ref and rendered only: revisions.go:80, dto.go:284, workflow.go:321":                                                                                true,
	"the constant fence family key: routinepolicy.go:492-499":                                                                                                                                               true,
	"the declaring caller's confined core workspace id, a routine-policy scope key: routinepolicy.go:149-150, routinepolicy.go:550":                                                                         true,
	"the id of the schedule or workflow a revision belongs to, compared before a restore: revisions.go:269, workflow.go:651":                                                                                true,
	"the initiator's actor kind, agent identity, session identity or runtime generation, replayed into the step actor beside its account id: workflow_run.go:837-842, workflow_work_run.go:18-28":           true,
	"the observed worker, tool or MCP endpoint and the edge's kind, mode, signal and confidence labels: ingest.go:65-87, ingest.go:145-147, dto.go:51-65":                                                   true,
	"the remote protocol's bounded projection, ids, hashes and verdicts only: workflow_run.go:1515-1537":                                                                                                    true,
	"the run, step, profile, key id, fingerprint or generation of an approved target binding: workflow_run.go:393-397":                                                                                      true,
}

func historicalOrchestrationNoneReason(kind model.Kind, reason string) bool {
	return strings.HasPrefix(string(kind), "orchestration.") && historicalOrchestrationNoneReasons[reason]
}

func TestHistoricalOrchestrationNoneReasonsAreExact(t *testing.T) {
	const original = "a step ref or slug, matched by stepRefPattern: workflow_graph.go:183"
	if !historicalOrchestrationNoneReason("orchestration.workflow", original) {
		t.Fatal("lost immutable historical reason")
	}
	for _, reason := range []string{original + " changed", strings.ReplaceAll(original, ":183", ":9999"), "new missing reader: workflow_graph.go:183"} {
		if historicalOrchestrationNoneReason("orchestration.workflow", reason) {
			t.Fatalf("admitted unrecorded reason %q", reason)
		}
	}
	if historicalOrchestrationNoneReason("notify.route", original) {
		t.Fatal("historical inventory covered a foreign module")
	}
}

// censusBootFixture registers real scratch schema through the runtime's module
// seam, so the test reaches the same census read as a production boot.
type censusBootFixture struct{ sdk.Module }

func (censusBootFixture) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{Name: "census-boot-fixture"}
}

func (censusBootFixture) RegisterSchema(reg store.ExtensionRegistry) error {
	return reg.Register(censusFixtureDescriptor("fixture.boot_none", model.KindText, model.None("no user")))
}

func TestBootWarnsWhenRetirementCensusIsUnready(t *testing.T) {
	prepareCompositionTestBoot(t)
	// The boot below opens a store and migrates every module; host load, not the product,
	// decides how long that takes. A fixed 60 s ran out under -race on a loaded runner
	// (race-full root-ak, and 5 of 5 alone on a CI host), so the context only guards a
	// hang, ending at the test binary's deadline less the reserve.
	testDeadline, hasDeadline := t.Deadline()
	ctx, cancel := context.WithDeadline(context.Background(), eventuallyDeadline(time.Now(), testDeadline, hasDeadline))
	defer cancel()
	var logs bytes.Buffer
	b := &bootState{cfg: bootConfig{
		DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test", NoIngest: true,
		Logger: slog.New(slog.NewJSONHandler(&logs, nil)),
	}}
	defer b.unwind()
	for _, phase := range []func(context.Context) error{b.configure, b.loadSigningCustody, b.buildRuntime} {
		if err := phase(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.rt.AddModule(censusBootFixture{}, sdk.Config{}); err != nil {
		t.Fatal(err)
	}
	if err := b.openStore(ctx); err != nil {
		t.Fatalf("an unready census must keep serving: %v", err)
	}
	defer func() { _ = b.st.Close() }()
	readiness := b.census.CompositionReadiness()
	if readiness.Ready() || !strings.Contains(readiness.Cause(), "fixture.boot_none.doc") {
		t.Fatalf("want citation-less None as the first cause, got %+v", readiness)
	}
	warnings := 0
	scanner := bufio.NewScanner(&logs)
	for scanner.Scan() {
		var record map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		if record["msg"] != "retirement: composition census is unready; account retirement is blocked" {
			continue
		}
		warnings++
		if record["level"] != "WARN" || record["cause"] != readiness.Cause() {
			t.Fatalf("want WARN with first readiness cause %q, got %v", readiness.Cause(), record)
		}
		t.Logf("boot operator signal: %s", scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if warnings != 1 {
		t.Fatalf("got %d retirement census warnings, want exactly one", warnings)
	}
}

// A declared module may lack a step only where the census names it as the
// absent reader: another cause, or another module's, does not excuse it.
func TestOnlyTheCensusNamingAModuleExcusesItsMissingStep(t *testing.T) {
	r := store.Readiness{Computed: true, Causes: []string{
		"session-cockpit: a module the enterprise edition declares registered no retirement reader",
		"synthetic.outside: an outside column with no declaration",
	}}
	if !censusNamesAbsentReader(r, "session-cockpit") {
		t.Error("the census names session-cockpit as its absent reader, and it is not excused")
	}
	for _, module := range []string{"eventing", "session", "synthetic"} {
		if censusNamesAbsentReader(r, module) {
			t.Errorf("%s is excused by a cause that does not name it as an absent reader", module)
		}
	}
	if censusNamesAbsentReader(store.Readiness{Computed: true}, "session-cockpit") {
		t.Error("a ready census excuses a missing step")
	}
}

// The set the API is composed from answers whether a declared module's outside store is
// present, with the census's own answer: boot binds it once the store is open and
// before the API is composed, so an edition's erasure gate decides on the same proof.
func TestTheComposedSetAsksWhetherADeclaredOutsideStoreIsPresent(t *testing.T) {
	testDeadline, hasDeadline := t.Deadline()
	ctx, cancel := context.WithDeadline(context.Background(), eventuallyDeadline(time.Now(), testDeadline, hasDeadline))
	defer cancel()
	prepareCompositionTestBoot(t)
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	where := store.OutsidePresence{Module: "outside-module", SQLiteFile: "outside/outside.db", PostgresSchema: "olivares_outside_module"}
	thisEdition.censusContributions = func() []store.CompositionContribution {
		return []store.CompositionContribution{{Edition: "synthetic", Modules: []string{"outside-module"},
			Presence: []store.OutsidePresence{where}}}
	}
	dir := t.TempDir()
	b := &bootState{cfg: bootConfig{DataDir: dir, Engine: "sqlite", DSN: ":memory:", Version: "test", NoIngest: true}}
	t.Cleanup(func() {
		b.unwind()
		if b.st != nil {
			_ = b.st.Close()
		}
	})
	for _, phase := range []func(context.Context) error{b.configure, b.loadSigningCustody, b.buildRuntime, b.openStore, b.bindIdentityAndLeadership} {
		if err := phase(ctx); err != nil {
			t.Fatal(err)
		}
	}
	ask := b.set.outsideStorePresence
	if ask == nil {
		t.Fatal("boot bound no presence answer to the composed module set")
	}
	if present, err := ask(ctx, "outside-module"); err != nil || present {
		t.Fatalf("a store never written = %v, %v; want absent", present, err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "outside-stores", "outside"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "outside-stores", "outside", "outside.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if present, err := ask(ctx, "outside-module"); err != nil || !present {
		t.Fatalf("a store an earlier build wrote = %v, %v; want present", present, err)
	}
	if present, err := ask(ctx, "undeclared-module"); err == nil || present {
		t.Errorf("a module declared without a presence = %v, %v; want an error", present, err)
	}
}

// TestAPresenceInAnEditionEntryIsDeclaredOnlyWhereTheEditionProtectsIt: a declared store in the
// edition's own entry of the data directory (store.OutsidePresence.SQLiteEntry) is declared only
// when the edition keeps that entry as its server data, so no folder is registered over the store.
func TestAPresenceInAnEditionEntryIsDeclaredOnlyWhereTheEditionProtectsIt(t *testing.T) {
	saved := thisEdition.serverDataEntries
	t.Cleanup(func() { thisEdition.serverDataEntries = saved })
	c := store.CompositionContribution{Edition: "synthetic", Modules: []string{"synthetic"},
		Presence: []store.OutsidePresence{{Module: "synthetic", SQLiteEntry: "synthetic-store", SQLiteFile: "synthetic.db"}}}
	declare := func(reg store.ExtensionRegistry) error {
		return declareCompositionReaders(reg, nil, []store.CompositionContribution{c})
	}
	thisEdition.serverDataEntries = []string{"another-entry"}
	if err := openCensusErr(t, declare); err == nil || !strings.Contains(err.Error(), `"synthetic-store"`) {
		t.Fatalf("an entry the edition does not protect: open = %v, want refused naming the entry", err)
	}
	thisEdition.serverDataEntries = []string{"another-entry", "synthetic-store"}
	if err := openCensusErr(t, declare); err != nil {
		t.Fatalf("an entry the edition protects: open = %v, want declared", err)
	}
}

// TestOutsidePresenceIsReadWhereTheStoreLives: the composition's probe looks for a declared
// outside store where it lives, a file under the data directory's outside-stores directory on
// SQLite and a schema on PostgreSQL, and never answers absent when it cannot look. A file of the
// same name anywhere else in the data directory is not the store.
func TestOutsidePresenceIsReadWhereTheStoreLives(t *testing.T) {
	ctx := context.Background()
	t.Run("sqlite", func(t *testing.T) {
		dir := t.TempDir()
		probe := outsidePresenceProbe(dir, store.EngineSQLite, nil)
		p := store.OutsidePresence{Module: "outside", SQLiteFile: "outside/outside.db", PostgresSchema: "olivares_outside"}
		if present, err := probe(ctx, p); err != nil || present {
			t.Fatalf("a store never written = %v, %v; want absent", present, err)
		}
		// The same relative path at the top of the data directory is not where the store lives.
		if err := os.MkdirAll(filepath.Join(dir, "outside"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "outside", "outside.db"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if present, err := probe(ctx, p); err != nil || present {
			t.Fatalf("a file outside the outside-stores directory = %v, %v; want absent", present, err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "outside-stores", "outside"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "outside-stores", "outside", "outside.db"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if present, err := probe(ctx, p); err != nil || !present {
			t.Fatalf("a store an earlier build wrote = %v, %v; want present", present, err)
		}
		if _, err := probe(ctx, store.OutsidePresence{Module: "outside", PostgresSchema: "olivares_outside"}); err == nil {
			t.Error("a presence with no SQLite location answered on a SQLite core")
		}
		// A store that predates the outside-stores directory lives in the edition's own entry
		// (SQLiteEntry): it is read there, and nowhere else.
		inEntry := store.OutsidePresence{Module: "outside", SQLiteEntry: "edition-store", SQLiteFile: "edition-store.db"}
		if present, err := probe(ctx, inEntry); err != nil || present {
			t.Fatalf("a store in an entry never written = %v, %v; want absent", present, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "outside-stores", "edition-store.db"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if present, err := probe(ctx, inEntry); err != nil || present {
			t.Fatalf("the file under outside-stores for a store in an entry = %v, %v; want absent", present, err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "edition-store"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "edition-store", "edition-store.db"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if present, err := probe(ctx, inEntry); err != nil || !present {
			t.Fatalf("a store in its entry = %v, %v; want present", present, err)
		}
	})
	t.Run("postgres", func(t *testing.T) {
		f := newPGSplitFixture(t, "presence", true)
		st, err := coreengine.Open(ctx, store.Config{Engine: store.EnginePostgres, DSN: f.appDSN, OwnerDSN: f.ownerDSN, AdminDSN: f.adminDSN}, nil)
		if err != nil {
			t.Fatalf("open the PostgreSQL core: %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })
		probe := outsidePresenceProbe("", store.EnginePostgres, st)
		p := store.OutsidePresence{Module: "outside", SQLiteFile: "outside/outside.db", PostgresSchema: "olivares_presence_probe"}
		if present, err := probe(ctx, p); err != nil || present {
			t.Fatalf("a schema never created = %v, %v; want absent", present, err)
		}
		// Created by another role: this store's role holds no privilege on it, and still sees it.
		db, err := sql.Open("pgx", roleDSNKeepUser(t, strings.TrimSpace(os.Getenv(pgProbeDSN)), f.db))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if _, err := db.ExecContext(ctx, `CREATE SCHEMA olivares_presence_probe`); err != nil {
			t.Fatal(err)
		}
		if present, err := probe(ctx, p); err != nil || !present {
			t.Fatalf("a schema another role created = %v, %v; want present", present, err)
		}
		if _, err := probe(ctx, store.OutsidePresence{Module: "outside", SQLiteFile: "outside/outside.db"}); err == nil {
			t.Error("a presence with no schema answered on a PostgreSQL core")
		}
	})
}
