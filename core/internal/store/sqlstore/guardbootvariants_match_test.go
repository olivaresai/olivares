// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
)

var (
	shippedCommunityAIOnce sync.Once
	shippedCommunityAIMan  guardManifest
	shippedCommunityAIGrp  guardEditionGraph
	shippedCommunityAIErr  error

	shippedBusinessAIOnce sync.Once
	shippedBusinessAIMan  guardManifest
	shippedBusinessAIGrp  guardEditionGraph
	shippedBusinessAIErr  error
)

// guardShippedCommunityAITermsGraph builds the shipped 102-node Community
// admission graph (51 Community + 51 Community-without-AI-terms editions with
// CodeEpoch >= 2) once per test binary.
func guardShippedCommunityAITermsGraph(t *testing.T) (guardManifest, guardEditionGraph) {
	t.Helper()
	shippedCommunityAIOnce.Do(func() {
		census := loadPublicReleaseCensus(t)
		tables := append([]string(nil), census.ProductCensus...)
		tables = append(tables, guardAccessEvidenceTables[:]...)
		tables = append(tables, "evals_comparison", "gitpublish_observation", "skills_revision")
		tables = append(tables, guardAITermsTables[:]...)
		shippedCommunityAIMan, shippedCommunityAIErr = buildGuardManifest(tables)
		if shippedCommunityAIErr != nil {
			return
		}
		shippedCommunityAIGrp, shippedCommunityAIErr = guardAdmissionGraphFor(shippedCommunityAIMan)
	})
	if shippedCommunityAIErr != nil {
		t.Fatalf("guardShippedCommunityAITermsGraph: %v", shippedCommunityAIErr)
	}
	return shippedCommunityAIMan, shippedCommunityAIGrp
}

// guardShippedBusinessAITermsGraph builds the shipped 255-node Business
// admission graph (including guardAITermsTables) once per test binary.
func guardShippedBusinessAITermsGraph(t *testing.T) (guardManifest, guardEditionGraph) {
	t.Helper()
	shippedBusinessAIOnce.Do(func() {
		census := loadPublicReleaseCensus(t)
		tables := append([]string(nil), census.ProductCensus...)
		tables = append(tables, guardAccessEvidenceTables[:]...)
		tables = append(tables, "evals_comparison", "gitpublish_observation", "skills_revision")
		tables = append(tables, commercialGuardFixtureTables...)
		tables = append(tables, guardAITermsTables[:]...)
		shippedBusinessAIMan, shippedBusinessAIErr = buildGuardManifest(tables)
		if shippedBusinessAIErr != nil {
			return
		}
		shippedBusinessAIGrp, shippedBusinessAIErr = guardAdmissionGraphFor(shippedBusinessAIMan)
	})
	if shippedBusinessAIErr != nil {
		t.Fatalf("guardShippedBusinessAITermsGraph: %v", shippedBusinessAIErr)
	}
	return shippedBusinessAIMan, shippedBusinessAIGrp
}

func countGuardV7WalkNodes(g guardEditionGraph) int {
	n := 0
	for _, epoch := range g.epochsDescending() {
		node, _ := g.node(epoch)
		if node.Manifest.CodeEpoch >= 2 {
			n++
		}
	}
	return n
}

func TestGuardBootClassifyActualStaysPrunedAndBounded(t *testing.T) {
	reg := freshBootstrapRegistry(t, registerFreshBootstrapModule)
	graph, err := buildGuardEditionGraph(reg.appendOnlyTables())
	if err != nil {
		t.Fatalf("buildGuardEditionGraph: %v", err)
	}
	currentNode, ok := graph.currentNode()
	if !ok {
		t.Fatalf("missing current edition %d in graph", graph.Current)
	}
	baseVariants, err := guardBootstrapVariantsAtNode(currentNode)
	if err != nil {
		t.Fatalf("guardBootstrapVariantsAtNode(current): %v", err)
	}
	if len(baseVariants) == 0 {
		t.Fatal("expected at least one current base variant")
	}

	// Pick one fresh variant at Current and one sealed 1-hop transition from a parent.
	freshActual := baseVariants[0].Receipts

	var upgradedActual []guardReceipt
	var predActual []guardReceipt
	empty, err := emptyRetainedDigest()
	if err != nil {
		t.Fatalf("emptyRetainedDigest: %v", err)
	}
	for _, parent := range graph.parentEpochs(graph.Current) {
		pNode, pok := graph.node(parent)
		if !pok {
			continue
		}
		pBases, perr := guardBootstrapVariantsAtNode(pNode)
		if perr != nil || len(pBases) == 0 {
			continue
		}
		edge, eerr := graph.edge(parent, graph.Current)
		if eerr != nil {
			continue
		}
		for _, src := range pBases {
			if !guardEditionSealEligible(edge, src) {
				continue
			}
			seal, serr := guardEditionTransitionSeal(edge, 0, empty, src.TerminalReceiptID)
			if serr != nil {
				t.Fatalf("guardEditionTransitionSeal: %v", serr)
			}
			predActual = src.Receipts
			upgradedActual = append(append([]guardReceipt(nil), src.Receipts...), seal)
			break
		}
		if len(upgradedActual) > 0 {
			break
		}
	}
	if len(upgradedActual) == 0 {
		t.Fatal("expected at least one parent transition variant")
	}

	for _, admission := range []bool{false, true} {
		cases := []struct {
			name   string
			actual []guardReceipt
		}{
			{name: "fresh", actual: freshActual},
			{name: "predecessor", actual: predActual},
			{name: "upgraded", actual: upgradedActual},
		}
		for _, tc := range cases {
			boot := &guardBootVariants{
				graph:           graph,
				variantsByEpoch: make(map[int64][]guardBootstrapReceiptVariant),
				admission:       admission,
			}
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)

			matches, diffs, cerr := boot.classifyActual(graph.Current, tc.actual)

			runtime.ReadMemStats(&after)
			if cerr != nil {
				t.Fatalf("admission=%v case=%s classifyActual: %v", admission, tc.name, cerr)
			}
			if len(diffs) != 0 {
				t.Fatalf("admission=%v case=%s unexpected diffs: %v", admission, tc.name, diffs)
			}
			if len(matches) != 1 {
				t.Fatalf("admission=%v case=%s matches=%d, want 1", admission, tc.name, len(matches))
			}
			if len(boot.variantsByEpoch) != 0 {
				t.Fatalf("admission=%v case=%s populated variantsByEpoch (%d entries) during valid boot classification",
					admission, tc.name, len(boot.variantsByEpoch))
			}
			// Guard against returning to full combinatorial DAG expansion (>1 GB allocated before).
			allocated := after.TotalAlloc - before.TotalAlloc
			if allocated > 16<<20 {
				t.Fatalf("admission=%v case=%s allocated %d bytes (> 16 MiB)", admission, tc.name, allocated)
			}
		}
	}
}

func TestGuardBootClassifyActualMismatchStaysBounded(t *testing.T) {
	manifest, admissionGraph := guardAdmissionBusinessGraph(t)
	nonAdmissionGraph, err := buildGuardEditionGraphFor(manifest)
	if err != nil {
		t.Fatalf("buildGuardEditionGraphFor: %v", err)
	}
	currentNode, ok := admissionGraph.node(admissionGraph.Current)
	if !ok {
		t.Fatalf("missing current edition %d", admissionGraph.Current)
	}
	currentBases, err := guardBootstrapVariantsAtNode(currentNode)
	if err != nil || len(currentBases) == 0 {
		t.Fatalf("guardBootstrapVariantsAtNode(current): %v (len=%d)", err, len(currentBases))
	}
	var currentV9 []guardReceipt
	for _, v := range currentBases {
		if v.State == guardEditionReceiptsCurrentV9Completed {
			currentV9 = v.Receipts
			break
		}
	}
	if len(currentV9) == 0 {
		t.Fatal("missing current v9 completed base variant")
	}

	// Build genuine bootstrap receipts from a census carrying one extra append-only table.
	foreignTables := make([]string, 0, len(manifest.Specs)+1)
	for _, spec := range manifest.Specs {
		foreignTables = append(foreignTables, spec.Key.Relation)
	}
	foreignTables = append(foreignTables, "fixture_unknown_module")
	foreignManifest, err := buildGuardManifest(foreignTables)
	if err != nil {
		t.Fatalf("buildGuardManifest(foreign): %v", err)
	}
	foreignReceipts, err := expectedGuardBootstrapReceipts(foreignManifest)
	if err != nil {
		t.Fatalf("expectedGuardBootstrapReceipts(foreign): %v", err)
	}

	// Build a distant unsupported predecessor (epoch 16) history.
	distantNode, ok := nonAdmissionGraph.node(16)
	if !ok {
		t.Fatal("missing epoch 16 node in graph")
	}
	distantBases, err := guardBootstrapVariantsAtNode(distantNode)
	if err != nil || len(distantBases) == 0 {
		t.Fatalf("guardBootstrapVariantsAtNode(16): %v", err)
	}

	// One foreign receipt mixed with valid current-edition receipts: only the
	// 1 receipt actually not in edition 52's history must be counted as such.
	mixedReceipts := append([]guardReceipt(nil), currentV9...)
	mixedReceipts[len(mixedReceipts)-1].CodeSHA256 = foreignManifest.CodeSHA256

	cases := []struct {
		name           string
		actual         []guardReceipt
		wantSubstrings []string
		forbid         []string
	}{
		{
			name:   "foreign census",
			actual: foreignReceipts,
			wantSubstrings: []string{
				fmt.Sprintf("store holds %d bootstrap receipt(s); %d not in the history of edition 52: epoch 52 (%s)",
					len(foreignReceipts), len(foreignReceipts), hexDigest(foreignManifest.CodeSHA256)),
				fmt.Sprintf("%s/path-52:", guardEditionReceiptsCurrentV9Completed),
				fmt.Sprintf("%s/path-52:", guardEditionReceiptsDirectV9Completed),
			},
			forbid: []string{"from unknown compiled census", "omitted"},
		},
		{
			name:   "one foreign receipt among six",
			actual: mixedReceipts,
			wantSubstrings: []string{
				fmt.Sprintf("store holds %d bootstrap receipt(s); 1 not in the history of edition 52: epoch 52 (%s)",
					len(mixedReceipts), hexDigest(foreignManifest.CodeSHA256)),
			},
			forbid: []string{"from unknown compiled census", "omitted"},
		},
		{
			name:   "missing first receipt",
			actual: currentV9[1:],
			wantSubstrings: []string{
				fmt.Sprintf("store holds %d bootstrap receipt(s) at compiled epoch(s) 52", len(currentV9)-1),
				fmt.Sprintf("%s/path-52:", guardEditionReceiptsCurrentV9Completed),
				fmt.Sprintf("%s/path-52:", guardEditionReceiptsDirectV9Completed),
			},
			forbid: []string{"not in the history", "unknown", "omitted"},
		},
		{
			name:   "distant predecessor",
			actual: distantBases[0].Receipts,
			wantSubstrings: []string{
				fmt.Sprintf("store holds %d bootstrap receipt(s) at compiled epoch(s) 16", len(distantBases[0].Receipts)),
				fmt.Sprintf("%s/path-52:", guardEditionReceiptsCurrentV9Completed),
				fmt.Sprintf("%s/path-52:", guardEditionReceiptsDirectV9Completed),
			},
			forbid: []string{"not in the history", "unknown", "omitted"},
		},
	}

	for _, cfg := range []struct {
		admission bool
		graph     guardEditionGraph
	}{
		{admission: false, graph: nonAdmissionGraph},
		{admission: true, graph: admissionGraph},
	} {
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				boot := &guardBootVariants{
					graph:           cfg.graph,
					variantsByEpoch: make(map[int64][]guardBootstrapReceiptVariant),
					admission:       cfg.admission,
				}
				runtime.GC()
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)

				matches, diffs, cerr := boot.classifyActual(cfg.graph.Current, tc.actual)

				runtime.ReadMemStats(&after)
				if cerr != nil {
					t.Fatalf("admission=%v case=%s classifyActual: %v", cfg.admission, tc.name, cerr)
				}
				if len(matches) != 0 {
					t.Fatalf("admission=%v case=%s unexpectedly matched %d variants", cfg.admission, tc.name, len(matches))
				}
				if len(boot.variantsByEpoch) != 0 {
					t.Fatalf("admission=%v case=%s populated variantsByEpoch (%d entries); mismatch diagnostic must not expand the full DAG",
						cfg.admission, tc.name, len(boot.variantsByEpoch))
				}
				allocated := after.TotalAlloc - before.TotalAlloc
				t.Logf("admission=%v case=%s allocated=%d bytes diffs=%d", cfg.admission, tc.name, allocated, len(diffs))
				if allocated > 16<<20 {
					t.Fatalf("admission=%v case=%s allocated %d bytes (> 16 MiB)", cfg.admission, tc.name, allocated)
				}
				if len(diffs) != len(currentBases)+1 {
					t.Fatalf("admission=%v case=%s diffs count = %d, want %d (summary + all %d base variants)",
						cfg.admission, tc.name, len(diffs), len(currentBases)+1, len(currentBases))
				}
				joined := strings.Join(diffs, "; ")
				for _, want := range tc.wantSubstrings {
					if !strings.Contains(joined, want) {
						t.Fatalf("admission=%v case=%s diagnostic missing %q:\n%s", cfg.admission, tc.name, want, joined)
					}
				}
				for _, bad := range tc.forbid {
					if strings.Contains(joined, bad) {
						t.Fatalf("admission=%v case=%s diagnostic must not contain %q:\n%s", cfg.admission, tc.name, bad, joined)
					}
				}
			})
		}
	}
}

func TestGuardBootMismatchRefusalIdentityAndLeadingText(t *testing.T) {
	manifest, graph := guardAdmissionBusinessGraph(t)
	currentNode, ok := graph.node(graph.Current)
	if !ok {
		t.Fatalf("missing current edition %d", graph.Current)
	}
	bases, err := guardBootstrapVariantsAtNode(currentNode)
	if err != nil || len(bases) == 0 {
		t.Fatalf("guardBootstrapVariantsAtNode(current): %v", err)
	}
	var currentV9 []guardReceipt
	for _, v := range bases {
		if v.State == guardEditionReceiptsCurrentV9Completed {
			currentV9 = v.Receipts
			break
		}
	}

	foreignTables := make([]string, 0, len(manifest.Specs)+1)
	for _, spec := range manifest.Specs {
		foreignTables = append(foreignTables, spec.Key.Relation)
	}
	foreignTables = append(foreignTables, "fixture_unknown_module")
	foreignManifest, err := buildGuardManifest(foreignTables)
	if err != nil {
		t.Fatalf("buildGuardManifest(foreign): %v", err)
	}
	foreignReceipts, err := expectedGuardBootstrapReceipts(foreignManifest)
	if err != nil {
		t.Fatalf("expectedGuardBootstrapReceipts(foreign): %v", err)
	}

	const wantPrefix = "sqlstore: the guard control plane's bootstrap receipts are not the ones this migration writes: bootstrap history is not an exact compiled current, predecessor, or transitioned variant ("
	for _, tc := range []struct {
		name     string
		receipts []guardReceipt
		wantInfo string
	}{
		{"foreign census", foreignReceipts, hexDigest(foreignManifest.CodeSHA256)},
		{"missing first receipt", currentV9[1:], "requires exactly"},
		{"missing middle receipt", append(append([]guardReceipt(nil), currentV9[:2]...), currentV9[3:]...), "requires exactly"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, dia := guardEmptyEditionSQLiteDB(t)
			seedGuardEditionVariant(t, db, dia, manifest, "52", tc.receipts)
			ctx := context.Background()

			for _, check := range []struct {
				label string
				fn    func() error
			}{
				{"admission", func() error { _, _, e := guardAdmissionClassifyReceipts(ctx, db, dia, manifest); return e }},
				{"migration", func() error { _, _, e := classifyGuardBootstrapReceiptVariant(ctx, db, dia, manifest); return e }},
			} {
				err1 := check.fn()
				err2 := check.fn()
				for call, e := range []error{err1, err2} {
					if !errors.Is(e, ErrGuardBootstrapReceiptsInvalid) {
						t.Fatalf("%s call %d: error = %v, want %v", check.label, call+1, e, ErrGuardBootstrapReceiptsInvalid)
					}
					msg := e.Error()
					if !strings.HasPrefix(msg, wantPrefix) {
						t.Fatalf("%s call %d: refusal prefix changed:\n got: %.200s\nwant prefix: %s", check.label, call+1, msg, wantPrefix)
					}
					if !strings.Contains(msg, tc.wantInfo) {
						t.Fatalf("%s call %d: refusal missing %q:\n%s", check.label, call+1, tc.wantInfo, msg)
					}
				}
				if err1.Error() != err2.Error() {
					t.Fatalf("%s refusal is not deterministic across cache:\ncall 1: %s\ncall 2: %s", check.label, err1.Error(), err2.Error())
				}
			}
		})
	}
}

// TestGuardCompletedV7WalkRefusalIsBounded exercises the REAL tracked-v7 callers
// (verifyGuardCompletedV7History on the Community graph and
// guardAdmissionVerifyCompletedV7History on the Business admission graph) and
// proves that the final refusal stays short (fits inside check-cross-edition.py's
// 2,000-char tail), bounded in heap allocation, honest about damaged vs foreign
// stores, and preserves every underlying cause to errors.Is without double-rendering.
func TestGuardCompletedV7WalkRefusalIsBounded(t *testing.T) {
	communityManifest, communityGraph := guardShippedCommunityAITermsGraph(t)
	communityCurrent, ok := communityGraph.node(communityGraph.Current)
	if !ok {
		t.Fatal("missing current Community edition")
	}
	businessManifest, businessGraph := guardShippedBusinessAITermsGraph(t)
	businessCurrent, ok := businessGraph.node(businessGraph.Current)
	if !ok {
		t.Fatal("missing current Business edition")
	}
	commNodes := countGuardV7WalkNodes(communityGraph)
	bizNodes := countGuardV7WalkNodes(businessGraph)
	if commNodes != 102 {
		t.Fatalf("shipped Community+AITerms graph has %d nodes with CodeEpoch>=2, want 102", commNodes)
	}
	if bizNodes != 255 {
		t.Fatalf("shipped Business+AITerms graph has %d nodes with CodeEpoch>=2, want 255", bizNodes)
	}

	firstV9 := func(node guardEditionNode) []guardReceipt {
		bases, err := guardBootstrapVariantsAtNode(node)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range bases {
			if v.State == guardEditionReceiptsCurrentV9Completed {
				return v.Receipts
			}
		}
		t.Fatalf("missing current_v9_completed base for epoch %d", node.Manifest.CodeEpoch)
		return nil
	}

	buildForeign := func(m guardManifest) (guardManifest, []guardReceipt) {
		tables := make([]string, 0, len(m.Specs)+1)
		for _, spec := range m.Specs {
			tables = append(tables, spec.Key.Relation)
		}
		tables = append(tables, "fixture_unknown_module")
		fm, err := buildGuardManifest(tables)
		if err != nil {
			t.Fatal(err)
		}
		receipts, err := expectedGuardBootstrapReceipts(fm)
		if err != nil {
			t.Fatal(err)
		}
		return fm, receipts
	}

	commV9 := firstV9(communityCurrent)
	bizV9 := firstV9(businessCurrent)
	commForeignM, commForeignR := buildForeign(communityManifest)
	bizForeignM, bizForeignR := buildForeign(businessManifest)

	const (
		phrase1 = "no authorized transition from the guard edition"
		phrase2 = "bootstrap history is not an exact compiled current, predecessor, or transitioned variant"
	)

	for _, tc := range []struct {
		name            string
		manifest        guardManifest
		receipts        []guardReceipt
		admission       bool
		minUnwrapCauses int
		walk            func(context.Context, guardEditionQuerier, dialect.Dialect, guardManifest) (guardEditionHistory, error)
		want            []string
		forbid          []string
	}{
		{
			name:            "community damaged store (102-node shipped graph)",
			manifest:        communityManifest,
			receipts:        commV9[1:],
			admission:       true,
			minUnwrapCauses: 102,
			walk:            guardAdmissionVerifyCompletedV7History,
			want: []string{
				phrase1, phrase2,
				fmt.Sprintf("store holds %d bootstrap receipt(s) at compiled epoch(s) 52", len(commV9)-1),
				"101 other compiled editions also refused",
			},
			forbid: []string{"not in the history", "unknown", "omitted", "older editions"},
		},
		{
			name:            "community foreign store (102-node shipped graph)",
			manifest:        communityManifest,
			receipts:        commForeignR,
			admission:       true,
			minUnwrapCauses: 102,
			walk:            guardAdmissionVerifyCompletedV7History,
			want: []string{
				phrase1, phrase2,
				fmt.Sprintf("store holds %d bootstrap receipt(s); %d not in the history of edition 52: epoch 52 (%s)",
					len(commForeignR), len(commForeignR), hexDigest(commForeignM.CodeSHA256)),
				"101 other compiled editions also refused",
			},
			forbid: []string{"from unknown compiled census", "omitted", "older editions"},
		},
		{
			name:            "business damaged store (255-node shipped graph)",
			manifest:        businessManifest,
			receipts:        bizV9[1:],
			admission:       true,
			minUnwrapCauses: 255,
			walk:            guardAdmissionVerifyCompletedV7History,
			want: []string{
				phrase1, phrase2,
				fmt.Sprintf("store holds %d bootstrap receipt(s) at compiled epoch(s) 52", len(bizV9)-1),
				"254 other compiled editions also refused",
			},
			forbid: []string{"not in the history", "unknown", "omitted", "older editions"},
		},
		{
			name:            "business foreign store (255-node shipped graph)",
			manifest:        businessManifest,
			receipts:        bizForeignR,
			admission:       true,
			minUnwrapCauses: 255,
			walk:            guardAdmissionVerifyCompletedV7History,
			want: []string{
				phrase1, phrase2,
				fmt.Sprintf("store holds %d bootstrap receipt(s); %d not in the history of edition 52: epoch 52 (%s)",
					len(bizForeignR), len(bizForeignR), hexDigest(bizForeignM.CodeSHA256)),
				"254 other compiled editions also refused",
			},
			forbid: []string{"from unknown compiled census", "omitted", "older editions"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, dia := guardEmptyEditionSQLiteDB(t)
			seedGuardEditionVariant(t, db, dia, tc.manifest, "52", tc.receipts)
			ctx := context.Background()

			// Clear both compiled caches, compile ONLY the binary's own current
			// manifest once (as a real boot does), and report that cold graph-build
			// cost separately from the v7 refusal walk itself.
			guardEditionCompiled.release()
			guardAdmissionCompiled.release()
			var coldGraphErr error
			coldGraphAlloc := allocatedBytes(func() {
				if tc.admission {
					_, coldGraphErr = guardAdmissionCompiled.get(tc.manifest)
				} else {
					_, coldGraphErr = guardEditionCompiled.get(tc.manifest)
				}
			})
			if coldGraphErr != nil {
				t.Fatalf("compile current graph: %v", coldGraphErr)
			}

			var err error
			walkAlloc := allocatedBytes(func() {
				_, err = tc.walk(ctx, db, dia, tc.manifest)
			})
			if err == nil {
				t.Fatal("expected refusal, got nil")
			}
			if !errors.Is(err, ErrGuardManifestNoEdge) {
				t.Fatalf("errors.Is(ErrGuardManifestNoEdge) = false: %v", err)
			}
			if !errors.Is(err, ErrGuardBootstrapReceiptsInvalid) {
				t.Fatalf("errors.Is(ErrGuardBootstrapReceiptsInvalid) = false: %v", err)
			}

			guardAdmissionCompiled.mu.Lock()
			admEntries := len(guardAdmissionCompiled.byDigest)
			guardAdmissionCompiled.mu.Unlock()
			guardEditionCompiled.mu.Lock()
			edEntries := len(guardEditionCompiled.byDigest)
			guardEditionCompiled.mu.Unlock()
			cacheEntries := admEntries + edEntries

			msg := err.Error()
			t.Logf("%s: len=%d bytes cold_graph_alloc=%d bytes walk_alloc=%d bytes cache_entries=%d (ed=%d adm=%d)\nLITERAL: %s",
				tc.name, len(msg), coldGraphAlloc, walkAlloc, cacheEntries, edEntries, admEntries, msg)
			if len(msg) >= 1900 {
				t.Fatalf("refusal length = %d bytes (>= 1900; risks truncating ADMISSION_REFUSALS out of 2000-byte log tail):\n%s", len(msg), msg)
			}
			maxWalkAlloc := uint64(32 << 20)
			if strings.Contains(tc.name, "255-node") {
				maxWalkAlloc = 64 << 20
			}
			if walkAlloc > maxWalkAlloc {
				t.Fatalf("v7 walk allocated %d bytes (> %d MiB)", walkAlloc, maxWalkAlloc>>20)
			}
			if cacheEntries != 1 {
				t.Fatalf("v7 walk compiled %d graphs into caches (ed=%d adm=%d), want 1 (must reuse current graph instead of compiling ancestors)", cacheEntries, edEntries, admEntries)
			}
			unwrapper, ok := err.(interface{ Unwrap() []error })
			if !ok {
				t.Fatalf("v7 walk error %T does not implement Unwrap() []error", err)
			}
			if got := len(unwrapper.Unwrap()); got < tc.minUnwrapCauses {
				t.Fatalf("Unwrap() returned %d errors, want >= %d (summary + every refused edition cause)", got, tc.minUnwrapCauses)
			}
			for _, w := range tc.want {
				if !strings.Contains(msg, w) {
					t.Fatalf("refusal missing %q:\n%s", w, msg)
				}
			}
			for _, bad := range tc.forbid {
				if strings.Contains(msg, bad) {
					t.Fatalf("refusal must not contain %q:\n%s", bad, msg)
				}
			}
		})
	}
}

// TestGuardMismatchDiagnosticBoundsCraftedContent proves that crafted ledgers
// with thousands of distinct epochs, thousands of unknown digests, or huge stored
// strings (rollout_id, unit_id, attempt_id) still produce a short, bounded error.
func TestGuardMismatchDiagnosticBoundsCraftedContent(t *testing.T) {
	_, graph := guardAdmissionBusinessGraph(t)
	currentNode, ok := graph.node(graph.Current)
	if !ok {
		t.Fatal("missing current edition")
	}
	currentBases, err := guardBootstrapVariantsAtNode(currentNode)
	if err != nil {
		t.Fatal(err)
	}
	var currentV9 []guardReceipt
	for _, v := range currentBases {
		if v.State == guardEditionReceiptsCurrentV9Completed {
			currentV9 = v.Receipts
			break
		}
	}

	boot := &guardBootVariants{
		graph:           graph,
		variantsByEpoch: make(map[int64][]guardBootstrapReceiptVariant),
		admission:       true,
	}

	t.Run("2000 distinct compiled epochs capped at 4", func(t *testing.T) {
		many := make([]guardReceipt, 2000)
		for i := range many {
			many[i] = currentV9[0]
			many[i].Epoch = int64(i + 1)
		}
		_, diffs, err := boot.classifyActual(graph.Current, many)
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(diffs, "; ")
		if !strings.Contains(joined, "at compiled epoch(s) 1, 2, 3, 4, and 1996 more") {
			t.Fatalf("epoch list not capped as expected:\n%s", joined)
		}
		if len(joined) >= 1600 {
			t.Fatalf("crafted 2000-epoch diagnostic too large: %d bytes", len(joined))
		}
	})

	t.Run("2000 distinct foreign digests capped at 4", func(t *testing.T) {
		many := make([]guardReceipt, 2000)
		for i := range many {
			many[i] = currentV9[0]
			many[i].Epoch = int64(i + 1)
			var d [32]byte
			binary.BigEndian.PutUint64(d[:8], uint64(i+1))
			d[31] = 0xff
			many[i].CodeSHA256 = d
		}
		_, diffs, err := boot.classifyActual(graph.Current, many)
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(diffs, "; ")
		if !strings.Contains(joined, "2000 not in the history of edition 52:") || !strings.Contains(joined, "and 1996 more") {
			t.Fatalf("not-in-history list not capped as expected:\n%s", joined)
		}
		if len(joined) >= 1600 {
			t.Fatalf("crafted 2000-digest diagnostic too large: %d bytes", len(joined))
		}
	})

	t.Run("64 KiB stored rollout_id and attempt_id truncated", func(t *testing.T) {
		huge := strings.Repeat("X", 64*1024)
		crafted := append([]guardReceipt(nil), currentV9...)
		crafted[0].RolloutID = huge
		crafted[0].AttemptID = huge

		// Verify receiptDifference itself bounds huge stored strings.
		rd := receiptDifference(crafted[0], currentV9[0])
		if len(rd) > 350 {
			t.Fatalf("receiptDifference did not bound 64 KiB stored string: len=%d", len(rd))
		}

		_, diffs, err := boot.classifyActual(graph.Current, crafted)
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(diffs, "; ")
		if len(joined) >= 1600 {
			t.Fatalf("crafted 64 KiB diagnostic too large: %d bytes", len(joined))
		}
		if !strings.Contains(joined, "...") {
			t.Fatalf("expected truncation ellipsis in crafted diagnostic:\n%s", joined)
		}
	})
}

// TestGuardCompletedV7WalkSelectsInformativeEdition covers B1: when a Community
// edition-28 ledger is opened under the 255-node Business graph, the walk must
// report edition 28's real refusal (broken inventory, incomplete v7 witness with
// cause in Unwrap, or missing receipt diffed against edition 28) instead of
// masking it behind edition 52's receipt mismatch.
func TestGuardCompletedV7WalkSelectsInformativeEdition(t *testing.T) {
	bizManifest, bizGraph := guardShippedBusinessAITermsGraph(t)
	comm28Node, ok := bizGraph.node(-28)
	if !ok {
		t.Fatal("missing Community edition -28 node in shipped Business graph")
	}
	comm28Bases, err := guardBootstrapVariantsAtNode(comm28Node)
	if err != nil {
		t.Fatal(err)
	}
	var comm28V9, comm28NoV7 []guardReceipt
	for _, v := range comm28Bases {
		if v.State == guardEditionReceiptsCurrentV9Completed && len(comm28V9) == 0 {
			comm28V9 = v.Receipts
		}
		if v.State == guardEditionReceiptsCurrent && !v.CompletedV7 && len(comm28NoV7) == 0 {
			comm28NoV7 = v.Receipts
		}
	}
	if len(comm28V9) == 0 || len(comm28NoV7) == 0 {
		t.Fatalf("missing Community-28 fixtures: v9=%d noV7=%d", len(comm28V9), len(comm28NoV7))
	}

	t.Run("community-28 receipts intact with broken inventory", func(t *testing.T) {
		db, dia := guardEmptyEditionSQLiteDB(t)
		// Insert only the valid Community-28 receipts, leaving inventory empty so
		// edition 28 matches receipts and fails on inventory verification.
		tx, err := db.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range comm28V9 {
			if _, err := insertGuardReceipt(context.Background(), tx, dia, r); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}

		_, err = guardAdmissionVerifyCompletedV7History(context.Background(), db, dia, bizManifest)
		if err == nil {
			t.Fatal("expected refusal, got nil")
		}
		msg := err.Error()
		t.Logf("B1(a) broken inventory: len=%d msg=%s", len(msg), msg)
		if strings.Contains(msg, "bootstrap history is not an exact compiled") {
			t.Fatalf("walk masked edition 28's inventory refusal behind edition 52's receipt mismatch:\n%s", msg)
		}
		if !strings.Contains(msg, "epoch 28:") {
			t.Fatalf("walk did not name matching edition 28:\n%s", msg)
		}
		if !strings.Contains(msg, "other compiled editions also refused") {
			t.Fatalf("walk missing other compiled editions count:\n%s", msg)
		}
	})

	t.Run("community-28 receipts intact with no completed v7 witness", func(t *testing.T) {
		db, dia := guardEmptyEditionSQLiteDB(t)
		seedGuardEditionVariant(t, db, dia, comm28Node.Manifest, "28", comm28NoV7)

		_, err := guardAdmissionVerifyCompletedV7History(context.Background(), db, dia, bizManifest)
		if err == nil {
			t.Fatal("expected refusal, got nil")
		}
		msg := err.Error()
		t.Logf("B1(b) incomplete v7 witness: len=%d msg=%s", len(msg), msg)
		if !strings.Contains(msg, "has no completed v7 witness") {
			t.Fatalf("walk masked incomplete v7 witness behind receipt mismatch:\n%s", msg)
		}
		unwrapper, ok := err.(interface{ Unwrap() []error })
		if !ok {
			t.Fatalf("error %T lacks Unwrap() []error", err)
		}
		foundWitnessCause := false
		for _, c := range unwrapper.Unwrap() {
			if strings.Contains(c.Error(), "has no completed v7 witness") {
				foundWitnessCause = true
				break
			}
		}
		if !foundWitnessCause {
			t.Fatalf("incomplete v7 witness cause missing from Unwrap() slice")
		}
	})

	t.Run("community-28 ledger missing one receipt diffs against edition 28", func(t *testing.T) {
		db, dia := guardEmptyEditionSQLiteDB(t)
		seedGuardEditionVariant(t, db, dia, comm28Node.Manifest, "28", comm28V9[1:])

		_, err := guardAdmissionVerifyCompletedV7History(context.Background(), db, dia, bizManifest)
		if err == nil {
			t.Fatal("expected refusal, got nil")
		}
		msg := err.Error()
		t.Logf("B1(c) missing receipt at edition 28: len=%d msg=%s", len(msg), msg)
		if !strings.Contains(msg, "epoch 28:") || !strings.Contains(msg, "path-28:") {
			t.Fatalf("walk did not diff damaged edition-28 ledger against edition 28:\n%s", msg)
		}
		if strings.Contains(msg, "not in the history of edition 52") {
			t.Fatalf("walk misdiagnosed damaged edition-28 ledger against edition 52:\n%s", msg)
		}
		if len(msg) >= 1900 {
			t.Fatalf("refusal length = %d (>= 1900):\n%s", len(msg), msg)
		}
	})
}

// TestGuardCompletedV7WalkBoundsCorruptLedgerAndShape covers B2: when the
// control-plane shape or receipt-ledger read fails (e.g. an edited receipt row
// or a lost DB connection), the walk evaluates ONLY the newest edition (1 cache
// entry, bounded memory) and keeps transient errors reachable via Unwrap.
func TestGuardCompletedV7WalkBoundsCorruptLedgerAndShape(t *testing.T) {
	commManifest, commGraph := guardShippedCommunityAITermsGraph(t)
	bizManifest, bizGraph := guardShippedBusinessAITermsGraph(t)
	commNode, _ := commGraph.node(commGraph.Current)
	bizNode, _ := bizGraph.node(bizGraph.Current)

	firstV9 := func(n guardEditionNode) []guardReceipt {
		bases, err := guardBootstrapVariantsAtNode(n)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range bases {
			if v.State == guardEditionReceiptsCurrentV9Completed {
				return v.Receipts
			}
		}
		t.Fatal("missing current v9 base")
		return nil
	}

	for _, tc := range []struct {
		name      string
		manifest  guardManifest
		receipts  []guardReceipt
		admission bool
		walk      func(context.Context, guardEditionQuerier, dialect.Dialect, guardManifest) (guardEditionHistory, error)
	}{
		{"community edited receipt (102-node)", commManifest, firstV9(commNode), true, guardAdmissionVerifyCompletedV7History},
		{"business edited receipt (255-node)", bizManifest, firstV9(bizNode), true, guardAdmissionVerifyCompletedV7History},
		{"non-admission edited receipt", commManifest, firstV9(commNode), false, verifyGuardCompletedV7History},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, dia := guardEmptyEditionSQLiteDB(t)
			seedGuardEditionVariant(t, db, dia, tc.manifest, "52", tc.receipts)
			// Corrupt one receipt row's body without updating receipt_id: temporarily
			// drop and then restore append-only triggers so verifyGuardControlPlaneShape
			// passes and the test exercises the corrupt-ledger (readErr) branch.
			rows, err := db.Query(`SELECT name, sql FROM sqlite_master WHERE type='trigger' AND tbl_name=? AND sql IS NOT NULL`, guardReceiptsTable)
			if err != nil {
				t.Fatal(err)
			}
			type trgDef struct{ name, sql string }
			var triggers []trgDef
			for rows.Next() {
				var td trgDef
				if err := rows.Scan(&td.name, &td.sql); err != nil {
					t.Fatal(err)
				}
				triggers = append(triggers, td)
			}
			rows.Close()
			if len(triggers) == 0 {
				t.Fatal("expected append-only triggers on guard receipts table")
			}
			for _, td := range triggers {
				if _, err := db.Exec(`DROP TRIGGER "` + td.name + `"`); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := db.Exec(`UPDATE ` + guardReceiptsTable + ` SET attempt_id = 'tampered-body' WHERE event_ordinal = 1`); err != nil {
				t.Fatal(err)
			}
			for _, td := range triggers {
				if _, err := db.Exec(td.sql); err != nil {
					t.Fatalf("restore trigger %s: %v", td.name, err)
				}
			}

			guardEditionCompiled.release()
			guardAdmissionCompiled.release()
			if tc.admission {
				if _, err := guardAdmissionCompiled.get(tc.manifest); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := guardEditionCompiled.get(tc.manifest); err != nil {
					t.Fatal(err)
				}
			}

			var werr error
			alloc := allocatedBytes(func() {
				_, werr = tc.walk(context.Background(), db, dia, tc.manifest)
			})
			if werr == nil {
				t.Fatal("expected refusal on edited receipt, got nil")
			}
			guardAdmissionCompiled.mu.Lock()
			admEntries := len(guardAdmissionCompiled.byDigest)
			guardAdmissionCompiled.mu.Unlock()
			guardEditionCompiled.mu.Lock()
			edEntries := len(guardEditionCompiled.byDigest)
			guardEditionCompiled.mu.Unlock()
			total := admEntries + edEntries

			t.Logf("%s: cache_entries=%d (ed=%d adm=%d) alloc=%d bytes len=%d err=%s",
				tc.name, total, edEntries, admEntries, alloc, len(werr.Error()), werr.Error())
			if tc.admission {
				if admEntries != 1 || edEntries > 1 {
					t.Fatalf("edited receipt compiled %d graphs (ed=%d adm=%d), want at most 1 per cache", total, edEntries, admEntries)
				}
			} else if total != 1 {
				t.Fatalf("edited receipt compiled %d graphs (ed=%d adm=%d), want 1", total, edEntries, admEntries)
			}
			if alloc > 32<<20 {
				t.Fatalf("edited receipt walk allocated %d bytes (> 32 MiB)", alloc)
			}
			if len(werr.Error()) >= 1900 {
				t.Fatalf("refusal too long (%d bytes)", len(werr.Error()))
			}
		})
	}

	t.Run("missing guard trigger compiles 1 entry", func(t *testing.T) {
		db, dia := guardEmptyEditionSQLiteDB(t)
		seedGuardEditionVariant(t, db, dia, bizManifest, "52", firstV9(bizNode))
		if _, err := db.Exec(`DROP TRIGGER "olivares_guard_receipts_no_delete"`); err != nil {
			t.Fatal(err)
		}
		guardEditionCompiled.release()
		guardAdmissionCompiled.release()
		if _, err := guardAdmissionCompiled.get(bizManifest); err != nil {
			t.Fatal(err)
		}
		var werr error
		alloc := allocatedBytes(func() {
			_, werr = guardAdmissionVerifyCompletedV7History(context.Background(), db, dia, bizManifest)
		})
		if werr == nil || !strings.Contains(werr.Error(), "olivares_guard_receipts_no_delete") {
			t.Fatalf("expected missing trigger refusal, got %v", werr)
		}
		guardAdmissionCompiled.mu.Lock()
		admEntries := len(guardAdmissionCompiled.byDigest)
		guardAdmissionCompiled.mu.Unlock()
		guardEditionCompiled.mu.Lock()
		edEntries := len(guardEditionCompiled.byDigest)
		guardEditionCompiled.mu.Unlock()
		if admEntries != 1 || edEntries > 1 {
			t.Fatalf("missing trigger compiled %d graphs (ed=%d adm=%d), want at most 1 per cache", admEntries+edEntries, edEntries, admEntries)
		}
		t.Logf("missing guard trigger (255-node): cache_entries=%d (ed=%d adm=%d) alloc=%d bytes len=%d", admEntries+edEntries, edEntries, admEntries, alloc, len(werr.Error()))
	})

	t.Run("canceled context stays transient and compiles 1 entry", func(t *testing.T) {
		db, dia := guardEmptyEditionSQLiteDB(t)
		seedGuardEditionVariant(t, db, dia, bizManifest, "52", firstV9(bizNode))
		guardEditionCompiled.release()
		guardAdmissionCompiled.release()
		if _, err := guardAdmissionCompiled.get(bizManifest); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := guardAdmissionVerifyCompletedV7History(ctx, db, dia, bizManifest)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled context error = %v, want context.Canceled reachable", err)
		}
		guardAdmissionCompiled.mu.Lock()
		admEntries := len(guardAdmissionCompiled.byDigest)
		guardAdmissionCompiled.mu.Unlock()
		guardEditionCompiled.mu.Lock()
		edEntries := len(guardEditionCompiled.byDigest)
		guardEditionCompiled.mu.Unlock()
		if admEntries != 1 || edEntries > 1 {
			t.Fatalf("canceled context compiled %d graphs (ed=%d adm=%d), want at most 1 per cache", admEntries+edEntries, edEntries, admEntries)
		}
	})
}

// TestGuardMatchActualAsRootEqualsClassifyActualWithAITerms covers B3: on the
// 255-node Business census WITH guardAITermsTables, for every profile node at
// CodeEpoch in {5, 28, 52} and for matching, sealed, and damaged ledgers,
// (len(matchActualAsRoot) > 0) must equal (len(direct.classifyActual) > 0).
func TestGuardMatchActualAsRootEqualsClassifyActualWithAITerms(t *testing.T) {
	bizManifest, bizGraph := guardShippedBusinessAITermsGraph(t)
	if n := countGuardV7WalkNodes(bizGraph); n != 255 {
		t.Fatalf("Business+AITerms graph has %d nodes, want 255", n)
	}
	boot := &guardBootVariants{
		graph:           bizGraph,
		variantsByEpoch: make(map[int64][]guardBootstrapReceiptVariant),
		admission:       true,
	}
	empty, err := emptyRetainedDigest()
	if err != nil {
		t.Fatal(err)
	}
	targetEpochs := map[int64]bool{5: true, 28: true, 52: true}
	checked := 0

	for _, graphKey := range bizGraph.epochsDescending() {
		node, _ := bizGraph.node(graphKey)
		if !targetEpochs[node.Manifest.CodeEpoch] {
			continue
		}
		directBoot, err := guardAdmissionCompiled.get(node.Manifest)
		if err != nil {
			t.Fatalf("guardAdmissionCompiled.get(key=%d epoch=%d): %v", graphKey, node.Manifest.CodeEpoch, err)
		}
		bases, err := guardBootstrapVariantsAtNode(node)
		if err != nil || len(bases) == 0 {
			t.Fatalf("base variants key=%d: %v", graphKey, err)
		}

		ledgers := []struct {
			kind     string
			receipts []guardReceipt
		}{
			{"matching_base", bases[len(bases)-1].Receipts},
			{"damaged", bases[len(bases)-1].Receipts[1:]},
		}
		// Build one sealed transition from every direct parent of node in its own
		// admission graph (this explicitly exercises the Business AI Terms bridge!).
		for _, pKey := range directBoot.parentEpochs(directBoot.graph.Current) {
			pNode, ok := directBoot.graph.node(pKey)
			if !ok {
				continue
			}
			pBases, perr := guardBootstrapVariantsAtNode(pNode)
			if perr != nil || len(pBases) == 0 {
				continue
			}
			edge, eerr := directBoot.edge(pKey, directBoot.graph.Current)
			if eerr != nil {
				continue
			}
			for _, src := range pBases {
				if !guardEditionSealEligible(edge, src) {
					continue
				}
				seal, serr := guardEditionTransitionSeal(edge, 0, empty, src.TerminalReceiptID)
				if serr != nil {
					t.Fatal(serr)
				}
				sealed := append(append([]guardReceipt(nil), src.Receipts...), seal)
				ledgers = append(ledgers, struct {
					kind     string
					receipts []guardReceipt
				}{fmt.Sprintf("sealed_from_%d", pKey), sealed})
				break
			}
		}

		for _, tc := range ledgers {
			matcher := boot.newActualMatcher(tc.receipts)
			gotRoot, merr := boot.matchActualAsRoot(graphKey, tc.receipts, matcher)
			if merr != nil {
				t.Fatalf("key=%d case=%s matchActualAsRoot: %v", graphKey, tc.kind, merr)
			}
			gotDirect, _, cerr := directBoot.classifyActual(directBoot.graph.Current, tc.receipts)
			if cerr != nil {
				t.Fatalf("key=%d case=%s direct classifyActual: %v", graphKey, tc.kind, cerr)
			}
			if (len(gotRoot) > 0) != (len(gotDirect) > 0) {
				t.Fatalf("key=%d (CodeEpoch=%d) case=%s mismatch: matchActualAsRoot=%d direct classifyActual=%d",
					graphKey, node.Manifest.CodeEpoch, tc.kind, len(gotRoot), len(gotDirect))
			}
			checked++
		}
	}
	if checked < 30 {
		t.Fatalf("expected >= 30 profile×epoch×ledger checks, ran %d", checked)
	}
	t.Logf("B3 equality verified across %d profile×epoch×ledger cases on 255-node Business+AITerms graph (manifest epoch %d)",
		checked, bizManifest.CodeEpoch)
}

// TestGuardMismatchDigestDiffPreservesBothDigestsAndClosesQuotes covers Minor 3:
// printed receipt diffs name the relation instead of the 64-char unit id, keep
// both 64-hex digests untruncated, close any quote cut by truncateGuardDiagnostic,
// and keep the full refusal under 1,900 bytes.
func TestGuardMismatchDigestDiffPreservesBothDigestsAndClosesQuotes(t *testing.T) {
	// Quote-closing contract of truncateGuardDiagnostic.
	quoted := `receipt public.audit_events/bootstrap differs: rollout_id: stored "` + strings.Repeat("a", 300) + `", this attempt "expected"`
	cut := truncateGuardDiagnostic(quoted, maxGuardMismatchDiffBytes)
	if len(cut) > maxGuardMismatchDiffBytes {
		t.Fatalf("truncateGuardDiagnostic exceeded limit: %d > %d", len(cut), maxGuardMismatchDiffBytes)
	}
	if strings.Count(cut, `"`)%2 != 0 {
		t.Fatalf("truncateGuardDiagnostic left an unclosed quote: %s", cut)
	}
	if !strings.HasSuffix(cut, `..."`) {
		t.Fatalf("truncateGuardDiagnostic inside quote = %q, want suffix ...\"", cut)
	}
	// Quote sitting on the exact byte dropped when shrinking from maxBytes-3 to maxBytes-4
	// must NOT append a spurious closing quote.
	const limit = 20
	atBoundary := strings.Repeat("x", limit-4) + `"` + "abcdef"
	cutBoundary := truncateGuardDiagnostic(atBoundary, limit)
	if len(cutBoundary) > limit || strings.Count(cutBoundary, `"`)%2 != 0 {
		t.Fatalf("truncateGuardDiagnostic boundary quote unbalanced or oversized: %q (len=%d)", cutBoundary, len(cutBoundary))
	}

	bizManifest, bizGraph := guardShippedBusinessAITermsGraph(t)
	curNode, _ := bizGraph.node(bizGraph.Current)
	bases, err := guardBootstrapVariantsAtNode(curNode)
	if err != nil {
		t.Fatal(err)
	}
	var currentV9 []guardReceipt
	for _, v := range bases {
		if v.State == guardEditionReceiptsCurrentV9Completed {
			currentV9 = v.Receipts
			break
		}
	}
	// Replace CodeSHA256 on every receipt with a distinct 64-hex digest (same cardinality!)
	// so every base variant prints a full digest difference.
	altered := append([]guardReceipt(nil), currentV9...)
	var fakeDigest [32]byte
	for i := range fakeDigest {
		fakeDigest[i] = byte(0xa0 + i)
	}
	for i := range altered {
		altered[i].CodeSHA256 = fakeDigest
	}
	boot := &guardBootVariants{
		graph:           bizGraph,
		variantsByEpoch: make(map[int64][]guardBootstrapReceiptVariant),
		admission:       true,
	}
	diffs, err := boot.mismatchDiagnostic(bizGraph.Current, altered)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(diffs, "; ")
	wantStored := hexDigest(fakeDigest)
	wantExpected := hexDigest(bizManifest.CodeSHA256)
	t.Logf("Minor 3 digest diff: len=%d\n%s", len(joined), joined)
	if !strings.Contains(joined, wantStored) {
		t.Fatalf("digest diff truncated stored 64-hex digest %s:\n%s", wantStored, joined)
	}
	if !strings.Contains(joined, wantExpected) {
		t.Fatalf("digest diff truncated expected 64-hex digest %s:\n%s", wantExpected, joined)
	}
	if strings.Contains(joined, currentV9[0].UnitID) {
		t.Fatalf("digest diff printed 64-char unit_id %s instead of relation name:\n%s", currentV9[0].UnitID, joined)
	}
	if !strings.Contains(joined, currentV9[0].Key.Relation) {
		t.Fatalf("digest diff missing relation name %s:\n%s", currentV9[0].Key.Relation, joined)
	}
	fullErr := formatGuardCompletedV7WalkError(
		fmt.Sprintf("epoch 52: %v: bootstrap history is not an exact compiled current, predecessor, or transitioned variant (%s)",
			ErrGuardBootstrapReceiptsInvalid, joined),
		254,
		[]error{ErrGuardBootstrapReceiptsInvalid},
	)
	if len(fullErr.Error()) >= 1900 {
		t.Fatalf("full digest-diff refusal length = %d (>= 1900):\n%s", len(fullErr.Error()), fullErr.Error())
	}
}

// TestMeasureSelectGuardEditionStandingV6RefusalSize measures (without changing)
// selectGuardEditionStanding's refusal byte size on a store with core v6 recorded
// and v7 not, for both the 102-node Community and 255-node Business shipped graphs.
func TestMeasureSelectGuardEditionStandingV6RefusalSize(t *testing.T) {
	commMan, commGraph := guardShippedCommunityAITermsGraph(t)
	bizMan, bizGraph := guardShippedBusinessAITermsGraph(t)

	for _, tc := range []struct {
		name     string
		manifest guardManifest
		graph    guardEditionGraph
	}{
		{"community_102", commMan, commGraph},
		{"business_255", bizMan, bizGraph},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, dia := guardEmptyEditionSQLiteDB(t)
			// Build a foreign receipt set (v6-recorded, v7-not scenario: standing walk refuses every edition).
			foreignTables := make([]string, 0, len(tc.manifest.Specs)+1)
			for _, s := range tc.manifest.Specs {
				foreignTables = append(foreignTables, s.Key.Relation)
			}
			foreignTables = append(foreignTables, "fixture_v6_foreign")
			fm, err := buildGuardManifest(foreignTables)
			if err != nil {
				t.Fatal(err)
			}
			fr, err := expectedGuardBootstrapReceipts(fm)
			if err != nil {
				t.Fatal(err)
			}
			seedGuardEditionVariant(t, db, dia, tc.manifest, "52", fr)
			_, _, err = selectGuardEditionStanding(context.Background(), db, dia, tc.graph)
			if err == nil {
				t.Fatal("expected refusal from selectGuardEditionStanding")
			}
			t.Logf("MEASURED selectGuardEditionStanding (%s, %d nodes): %d bytes",
				tc.name, countGuardV7WalkNodes(tc.graph), len(err.Error()))
		})
	}
}
