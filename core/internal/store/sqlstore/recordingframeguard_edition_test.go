// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
)

// recordingframeguard_edition_test.go pins the guard edition plane of the recording frame
// guard (DR): the membership bits are not stored or hashed, every existing edition keeps its
// digests, DR reshapes exactly the recording frame entry, and its edge is sealed by both
// manifest digests.

func recordingGuardCensuses(t *testing.T) (publishedDA, full, business []string) {
	t.Helper()
	published := loadPublicReleaseCensus(t)
	publishedDA = append(append([]string(nil), published.ProductCensus...), guardAccessEvidenceTables[:]...)
	full = append(append([]string(nil), publishedDA...), "evals_comparison", "gitpublish_observation", "skills_revision")
	business = append(append([]string(nil), full...), commercialGuardFixtureTables...)
	return publishedDA, full, business
}

func withoutTable(tables []string, drop string) []string {
	out := make([]string, 0, len(tables))
	for _, table := range tables {
		if table != drop {
			out = append(out, table)
		}
	}
	return out
}

// guardEncoderFrozenPath holds, frozen from the release before the recording frame
// guard and the uint16 membership, every manifest the edition graphs of four censuses held
// there (the published product census, its full module census, the Business census and a
// core census): the encoder's whole input, every field of every entry, and its output, the
// definition, spec and code digests.
const guardEncoderFrozenPath = "testdata/guard-encoder-frozen.json"

type guardEncoderFrozen struct {
	Source    string      `json:"source"`
	Specs     []guardSpec `json:"specs"`
	Manifests []struct {
		Census     string `json:"census"`
		Format     int64  `json:"format"`
		Epoch      int64  `json:"epoch"`
		Specs      []int  `json:"specs"`
		CodeSHA256 string `json:"code_sha256"`
	} `json:"manifests"`
}

func loadGuardEncoderFrozen(t *testing.T) guardEncoderFrozen {
	t.Helper()
	raw, err := os.ReadFile(guardEncoderFrozenPath)
	if err != nil {
		t.Fatal(err)
	}
	var frozen guardEncoderFrozen
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&frozen); err != nil {
		t.Fatalf("decode %s: %v", guardEncoderFrozenPath, err)
	}
	if len(frozen.Specs) == 0 || len(frozen.Manifests) == 0 {
		t.Fatalf("%s freezes nothing", guardEncoderFrozenPath)
	}
	return frozen
}

func (f guardEncoderFrozen) manifest(t *testing.T, i int) guardManifest {
	t.Helper()
	m := f.Manifests[i]
	out := guardManifest{Format: m.Format, CodeEpoch: m.Epoch}
	for _, s := range m.Specs {
		out.Specs = append(out.Specs, f.Specs[s])
	}
	return out
}

// The membership is an in-memory set, and widening it to uint16 for bit 8 changed no byte
// the encoder writes. The frozen inputs are encoded again by this build's encoder, which
// must give the digests that release gave, byte for byte. The inputs are frozen rather than
// rebuilt from this tree, so an unrelated later change to an edition node does not move
// this test: it judges the encoder, and the next test judges what DR changes.
func TestGuardEditionMembershipWideningKeepsEveryDigest(t *testing.T) {
	if guardDeltaRecordingRelease != 1<<8 || guardDeltaCommercial != 1<<7 {
		t.Fatalf("DR is bit %d and the commercial profile bit %d; DR must take bit 8 beside bit 7", guardDeltaRecordingRelease, guardDeltaCommercial)
	}
	if guardEditionMembership(guardDeltaRecordingRelease) == 0 {
		t.Fatal("the membership cannot hold bit 8")
	}
	frozen := loadGuardEncoderFrozen(t)
	for i, spec := range frozen.Specs {
		def, err := spec.Definition.definitionDigest(spec.Key)
		if err != nil {
			t.Fatal(err)
		}
		entry, err := spec.specDigest()
		if err != nil {
			t.Fatal(err)
		}
		if def != spec.DefinitionSHA256 || entry != spec.SpecSHA256 {
			t.Fatalf("frozen spec %d (%s): definition %s spec %s, frozen %s %s", i, spec.Key,
				hexDigest(def), hexDigest(entry), hexDigest(spec.DefinitionSHA256), hexDigest(spec.SpecSHA256))
		}
	}
	for i, m := range frozen.Manifests {
		got, err := frozen.manifest(t, i).manifestDigest()
		if err != nil {
			t.Fatal(err)
		}
		if hexDigest(got) != m.CodeSHA256 {
			t.Fatalf("%s edition %d: code digest %s, frozen %s (%s)", m.Census, m.Epoch, hexDigest(got), m.CodeSHA256, frozen.Source)
		}
	}
}

// The constructor, too, keeps every edition the release before the change compiled: each
// census's graph is built by THIS build, as the frozen manifests were built there, and every
// frozen manifest (editions 1-28) must be a node of it with the same relations and the same
// code digest. The encoder test above cannot see a change to what the constructor feeds it
// (an entry's definition, the base census); this one does.
func TestGuardEditionConstructorKeepsEveryFrozenDigest(t *testing.T) {
	frozen := loadGuardEncoderFrozen(t)
	publishedDA, full, business := recordingGuardCensuses(t)
	core := append([]string{"audit_events", "set_seen_jtis", guardEpoch2UserTombstoneTable, guardEpoch2DirectoryTombstoneTable}, guardAccessEvidenceTables[:]...)
	censuses := map[string][]string{"publishedDA": publishedDA, "full": full, "business": business, "core": core}
	relationsOf := func(m guardManifest) string {
		names := make([]string, 0, len(m.Specs))
		for _, spec := range m.Specs {
			names = append(names, spec.Key.Relation)
		}
		sort.Strings(names)
		return strings.Join(names, ",")
	}
	built := map[string][]guardManifest{}
	for name, tables := range censuses {
		manifest, err := buildGuardManifest(tables)
		if err != nil {
			t.Fatal(err)
		}
		graph, err := guardAdmissionGraphFor(manifest)
		if err != nil {
			t.Fatal(err)
		}
		for _, epoch := range graph.epochsDescending() {
			node, _ := graph.node(epoch)
			built[name] = append(built[name], node.Manifest)
		}
	}
	for i, m := range frozen.Manifests {
		want := frozen.manifest(t, i)
		found := false
		for _, got := range built[m.Census] {
			if got.CodeEpoch != m.Epoch || relationsOf(got) != relationsOf(want) {
				continue
			}
			found = true
			if hexDigest(got.CodeSHA256) != m.CodeSHA256 {
				t.Errorf("%s edition %d: this build constructs code digest %s, the frozen release %s", m.Census, m.Epoch, hexDigest(got.CodeSHA256), m.CodeSHA256)
			}
		}
		if !found {
			t.Errorf("%s edition %d over %d relations is no longer a node this build constructs", m.Census, m.Epoch, len(want.Specs))
		}
	}
}

// Setting bit 8 is a different edition. Each frozen census at an edition before DR that holds
// recording_frame is built by this build at that edition and at its DR twin (the same
// membership with bit 8): the twin has another code digest, and the only entry that differs
// is recording_frame's guard. The fixture supplies only the censuses and editions; both
// sides are this build's, so the test moves with nothing but DR.
func TestGuardEditionBitEightChangesTheDigest(t *testing.T) {
	frozen := loadGuardEncoderFrozen(t)
	checked := 0
	for i, m := range frozen.Manifests {
		census := frozen.manifest(t, i)
		membership, ok := guardEditionMembershipForEpoch(m.Epoch)
		if !ok || !membership.has(guardDeltaAccessEvidence) || membership.has(guardDeltaRecordingRelease) {
			continue
		}
		tables := make([]string, 0, len(census.Specs))
		holdsFrame := false
		for _, spec := range census.Specs {
			tables = append(tables, spec.Key.Relation)
			holdsFrame = holdsFrame || spec.Key.Relation == dialect.RecordingFrameTable
		}
		if !holdsFrame {
			continue
		}
		twin, found := int64(0), false
		for _, n := range guardEditionNodes {
			if n.Membership == membership|guardEditionMembership(guardDeltaRecordingRelease) {
				twin, found = n.Epoch, true
			}
		}
		if !found {
			t.Fatalf("%s edition %d has no DR twin", m.Census, m.Epoch)
		}
		before, err := buildGuardManifestAtEpoch(tables, m.Epoch)
		if err != nil {
			t.Fatal(err)
		}
		after, err := buildGuardManifestAtEpoch(tables, twin)
		if err != nil {
			t.Fatal(err)
		}
		if after.CodeSHA256 == before.CodeSHA256 {
			t.Fatalf("%s edition %d and its DR twin %d share a code digest", m.Census, m.Epoch, twin)
		}
		if len(after.Specs) != len(before.Specs) {
			t.Fatalf("%s: DR twin %d has %d entries, edition %d %d", m.Census, twin, len(after.Specs), m.Epoch, len(before.Specs))
		}
		for j, spec := range after.Specs {
			old := before.Specs[j]
			if spec.Key != old.Key {
				t.Fatalf("%s: entry %d is %s at %d and %s at %d", m.Census, j, spec.Key, twin, old.Key, m.Epoch)
			}
			same := spec.SpecSHA256 == old.SpecSHA256
			if (spec.Key.Relation == dialect.RecordingFrameTable) == same {
				t.Fatalf("%s: %s at DR twin %d same=%t as edition %d; only recording_frame may change, and it must", m.Census, spec.Key, twin, same, m.Epoch)
			}
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no frozen edition carried recording_frame over the access-evidence delta")
	}
}

// A census with recording_frame over the access-evidence delta carries DR; one without it
// (core alone) keeps its edition, and so does a census before access evidence.
func TestRecordingFrameGuardCensusEpochs(t *testing.T) {
	publishedDA, full, business := recordingGuardCensuses(t)
	published := loadPublicReleaseCensus(t)
	core := append([]string{"audit_events", "set_seen_jtis", guardEpoch2UserTombstoneTable, guardEpoch2DirectoryTombstoneTable}, guardAccessEvidenceTables[:]...)
	for _, tc := range []struct {
		name   string
		tables []string
		epoch  int64
	}{
		{"published with access evidence", publishedDA, 31},
		{"all modules", full, 52},
		{"Business", business, 52},
		{"all modules without the recording frame", withoutTable(full, dialect.RecordingFrameTable), 28},
		{"core", core, 5},
		{"core with the recording frame", append(append([]string(nil), core...), dialect.RecordingFrameTable), 29},
		{"published before access evidence", published.ProductCensus, 4},
	} {
		epoch, err := guardManifestEpochForCensus(tc.tables)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if epoch != tc.epoch {
			t.Fatalf("%s: epoch %d, want %d", tc.name, epoch, tc.epoch)
		}
	}
	if guardCodeEpoch != 52 {
		t.Fatalf("guardCodeEpoch = %d, want 52", guardCodeEpoch)
	}
	for epoch := int64(29); epoch <= 52; epoch++ {
		membership, ok := guardEditionMembershipForEpoch(epoch)
		base, baseOK := guardEditionMembershipForEpoch(epoch - 24)
		if !ok || !baseOK || membership != base.with(guardDeltaRecordingRelease) || base.has(guardDeltaRecordingRelease) {
			t.Fatalf("edition %d is not edition %d with DR", epoch, epoch-24)
		}
	}
}

// recording_frame keeps the shared guard in every edition without DR and carries its own
// guard in every edition with it; no other entry differs between the two.
func TestRecordingFrameGuardDefinitionFollowsTheEdition(t *testing.T) {
	_, full, _ := recordingGuardCensuses(t)
	before, err := buildGuardManifestAtEpoch(full, 28)
	if err != nil {
		t.Fatal(err)
	}
	after, err := buildGuardManifestAtEpoch(full, 52)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Specs) != len(after.Specs) {
		t.Fatalf("28 has %d entries and 52 has %d", len(before.Specs), len(after.Specs))
	}
	changed := 0
	for i, old := range before.Specs {
		now := after.Specs[i]
		if old.Key != now.Key {
			t.Fatalf("entry %d: %s and %s", i, old.Key, now.Key)
		}
		if old.Key.Relation == dialect.RecordingFrameTable {
			if old.Definition.Function.Name != dialect.BlockMutationFn || now.Definition.Function.Name != dialect.RecordingFrameGuardFn ||
				now.Definition.Function.Src != dialect.RecordingFrameGuardBody || !now.Definition.Function.ConfigNull {
				t.Fatalf("recording_frame: %s -> %s", old.Definition.Function.Name, now.Definition.Function.Name)
			}
			changed++
			continue
		}
		if !guardSpecsByteIdentical(old, now) {
			t.Fatalf("%s changed between 28 and 52", old.Key)
		}
	}
	if changed != 1 {
		t.Fatalf("%d recording_frame entries", changed)
	}
}

// The DR edge adds nothing and reshapes exactly recording_frame; every other edge into a DR
// edition reshapes nothing; and no other delta may change a carried entry.
func TestGuardReshapeEdgeCarriesOnlyTheFrameGuard(t *testing.T) {
	_, full, _ := recordingGuardCensuses(t)
	graph, err := buildGuardEditionGraph(full)
	if err != nil {
		t.Fatal(err)
	}
	reshape, err := graph.edge(28, 52)
	if err != nil {
		t.Fatal(err)
	}
	if len(reshape.Additions) != 0 || len(reshape.Reshapes) != 1 ||
		reshape.Reshapes[0].To.Key.Relation != dialect.RecordingFrameTable ||
		reshape.Reshapes[0].From.Definition.Function.Name != dialect.BlockMutationFn ||
		reshape.Reshapes[0].To.Definition.Function.Name != dialect.RecordingFrameGuardFn {
		t.Fatalf("the 28 -> 52 edge = %d additions, %d reshapes", len(reshape.Additions), len(reshape.Reshapes))
	}
	skills, err := graph.edge(49, 52)
	if err != nil {
		t.Fatal(err)
	}
	if len(skills.Reshapes) != 0 || len(skills.Additions) != 1 {
		t.Fatalf("the 49 -> 52 edge = %d additions, %d reshapes", len(skills.Additions), len(skills.Reshapes))
	}
	from, _ := graph.node(28)
	to, _ := graph.node(52)
	if _, err := guardEdgeBetween(from.Manifest, to.Manifest, 28, 52, guardDeltaSkills, nil); err == nil ||
		!strings.Contains(err.Error(), "instead of carrying it forward byte-identically") {
		t.Fatalf("a non-DR edge changed the frame guard: %v", err)
	}
	if _, err := guardEdgeBetween(from.Manifest, from.Manifest, 28, 28, guardDeltaRecordingRelease, nil); err == nil {
		t.Fatal("a DR edge that changes nothing was accepted")
	}
	for _, epoch := range graph.epochsDescending() {
		for _, parent := range graph.parentEpochs(epoch) {
			edge, err := graph.edge(parent, epoch)
			if err != nil {
				t.Fatalf("%d -> %d: %v", parent, epoch, err)
			}
			delta, _ := guardEditionEdgeDelta(parent, epoch)
			if (delta == guardDeltaRecordingRelease) != (len(edge.Reshapes) == 1) {
				t.Fatalf("%d -> %d (%s) reshapes %d entries", parent, epoch, delta, len(edge.Reshapes))
			}
		}
	}
}

// The reshape edge is sealed by both manifest digests, and the history verification refuses
// a reshape whose seal names only the target or another predecessor.
func TestGuardReshapeNotSealedByBothDigestsIsRefused(t *testing.T) {
	_, full, _ := recordingGuardCensuses(t)
	graph, err := buildGuardEditionGraph(full)
	if err != nil {
		t.Fatal(err)
	}
	edge, err := graph.edge(28, 52)
	if err != nil {
		t.Fatal(err)
	}
	attempt := guardEditionSealAttemptID(edge)
	if !strings.Contains(attempt, hexDigest(edge.From.CodeSHA256)) || !strings.Contains(attempt, hexDigest(edge.To.CodeSHA256)) {
		t.Fatalf("the reshape seal %q does not name both digests", attempt)
	}
	targetOnly := edge
	targetOnly.Reshapes = nil
	if guardEditionSealAttemptID(targetOnly) == attempt {
		t.Fatal("a target-only seal names the reshape")
	}
	otherSource := edge
	otherSource.From.CodeSHA256[0] ^= 0xff
	if guardEditionSealAttemptID(otherSource) == attempt {
		t.Fatal("a seal over another predecessor digest names this reshape")
	}

	source, _ := graph.node(28)
	target, _ := graph.node(52)
	variants, err := guardBootstrapReceiptVariants(source.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	var base *guardBootstrapReceiptVariant
	for i := range variants {
		if variants[i].Path == "28" && variants[i].State == guardEditionReceiptsCurrentV9Completed {
			base = &variants[i]
			break
		}
	}
	if base == nil {
		t.Fatal("missing the completed epoch-28 history")
	}
	empty, err := emptyRetainedDigest()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edge guardManifestEdge
		pass bool
	}{
		{"sealed by both digests", edge, true},
		{"sealed by the target digest only", targetOnly, false},
		{"sealed over another predecessor digest", otherSource, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seal, err := guardEditionTransitionSeal(tc.edge, 0, empty, base.TerminalReceiptID)
			if err != nil {
				t.Fatal(err)
			}
			db, dia := guardEmptyEditionSQLiteDB(t)
			receipts := append(append([]guardReceipt(nil), base.Receipts...), seal)
			seedGuardEditionVariant(t, db, dia, target.Manifest, "28>52", receipts)
			history, err := verifyGuardEditionHistory(context.Background(), db, dia, target.Manifest)
			if tc.pass {
				if err != nil || history.Kind != guardEditionHistoryTransitioned || history.Path != "28>52" {
					t.Fatalf("the sealed reshape was refused: %+v %.400s", history, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("a reshape not sealed by both digests was accepted: %+v", history)
			}
		})
	}
}

// The inventory admits one re-activation of the frame guard, the reshape, and nothing else
// twice.
func TestGuardInventoryAdmitsOnlyTheFrameReshapeTwice(t *testing.T) {
	_, full, _ := recordingGuardCensuses(t)
	graph, err := buildGuardEditionGraph(full)
	if err != nil {
		t.Fatal(err)
	}
	target, _ := graph.node(52)
	lineage := guardLineageForPath(t, target.Manifest, "28>52")
	expected := guardActivationExpectationsForLineage(lineage)
	last := expected[len(expected)-1]
	if last.Spec.Key.Relation != dialect.RecordingFrameTable || last.Epoch != 52 {
		t.Fatalf("the 28>52 lineage ends with %s at %d, want the recording frame reshape at 52", last.Spec.Key, last.Epoch)
	}
	retained, err := emptyRetainedDigest()
	if err != nil {
		t.Fatal(err)
	}
	event := func(e guardActivationExpectation) inventoryEvent {
		return inventoryEvent{
			Kind: inventoryActivate, Key: e.Spec.Key, Producer: e.Spec.Producer, Format: target.Manifest.Format,
			CodeEpoch: e.Epoch, DefinitionSHA256: e.Spec.DefinitionSHA256, SpecSHA256: e.Spec.SpecSHA256,
			DesiredEnableState: e.Spec.DesiredEnableState, LegacyAllowedStates: e.Spec.LegacyAllowedStates,
			RetainedSHA256: retained,
		}
	}
	var other guardActivationExpectation
	for _, e := range expected {
		if e.Spec.Key.Relation == "audit_events" {
			other = e
		}
	}
	for _, tc := range []struct {
		name  string
		extra []guardActivationExpectation
		want  error
	}{
		{"the reshape", nil, nil},
		{"a second reshape", []guardActivationExpectation{last}, ErrGuardInventoryUnsupported},
		{"a re-activation of another entry", []guardActivationExpectation{other}, ErrGuardInventoryUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, dia := guardEmptyEditionSQLiteDB(t)
			events := make([]inventoryEvent, 0, len(expected)+1)
			for _, e := range append(append([]guardActivationExpectation(nil), expected...), tc.extra...) {
				events = append(events, event(e))
			}
			tx, err := db.BeginTx(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := appendInventoryEvents(context.Background(), tx, dia, events); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			_, _, err = verifyInventoryChain(context.Background(), db, dia, target.Manifest)
			if tc.want == nil && err != nil {
				t.Fatalf("the reshaped inventory was refused: %.400s", err)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("refusal = %v, want %v", err, tc.want)
			}
		})
	}
}
