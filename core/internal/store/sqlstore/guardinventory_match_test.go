// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// lineagesEndingAt is the unpruned enumerator oracle moved from production code now that
// production uses guardInventoryLineageMatcher. Tests and the property check below use it
// as an independent reference.
func (g guardEditionGraph) lineagesEndingAt(epoch int64) ([]guardEditionLineage, error) {
	node, ok := g.node(epoch)
	if !ok {
		return nil, fmt.Errorf("%w: edition %d is not in this graph", ErrGuardManifestNoEdge, epoch)
	}
	out := []guardEditionLineage{{Nodes: []guardEditionNode{node}}}
	for _, parent := range g.parentEpochs(epoch) {
		edge, err := g.edge(parent, epoch)
		if err != nil {
			return nil, err
		}
		prefixes, err := g.lineagesEndingAt(parent)
		if err != nil {
			return nil, err
		}
		for _, prefix := range prefixes {
			out = append(out, prefix.extend(node, edge))
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if len(out[i].Nodes) != len(out[j].Nodes) {
			return len(out[i].Nodes) < len(out[j].Nodes)
		}
		return out[i].path() < out[j].path()
	})
	return out, nil
}

// guardEditionLineagesFor enumerates every compiled candidate history ending at a
// manifest's own edition using the unpruned oracle.
func guardEditionLineagesFor(manifest guardManifest) ([]guardEditionLineage, error) {
	graph, err := guardEditionGraphFor(manifest)
	if err != nil {
		return nil, err
	}
	return graph.lineagesEndingAt(manifest.CodeEpoch)
}

// guardAdmissionLineagesOracle enumerates compiled lineages on an admission graph with
// memoization over graph nodes (still independent of guardInventoryLineageMatcher and
// verified against verifyGuardActivationExpectations).
func guardAdmissionLineagesOracle(g guardEditionGraph, epoch int64, memo map[int64][]guardEditionLineage) ([]guardEditionLineage, error) {
	if cached, ok := memo[epoch]; ok {
		return cached, nil
	}
	node, ok := g.node(epoch)
	if !ok {
		return nil, fmt.Errorf("%w: edition %d is not in this graph", ErrGuardManifestNoEdge, epoch)
	}
	out := []guardEditionLineage{{Nodes: []guardEditionNode{node}}}
	for _, parent := range guardAdmissionParentEpochs(g, epoch) {
		edge, err := guardAdmissionEdge(g, parent, epoch)
		if err != nil {
			return nil, err
		}
		prefixes, err := guardAdmissionLineagesOracle(g, parent, memo)
		if err != nil {
			return nil, err
		}
		for _, prefix := range prefixes {
			out = append(out, prefix.extend(node, edge))
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if len(out[i].Nodes) != len(out[j].Nodes) {
			return len(out[i].Nodes) < len(out[j].Nodes)
		}
		return out[i].path() < out[j].path()
	})
	memo[epoch] = out
	return out, nil
}

func guardInventoryEventsForExpectations(manifest guardManifest, expected []guardActivationExpectation) ([]inventoryEvent, error) {
	retained, err := emptyRetainedDigest()
	if err != nil {
		return nil, err
	}
	events := make([]inventoryEvent, 0, len(expected))
	for i, exp := range expected {
		spec := exp.Spec
		events = append(events, inventoryEvent{
			EventOrdinal:        int64(i + 1),
			Kind:                inventoryActivate,
			Key:                 spec.Key,
			Producer:            spec.Producer,
			Format:              manifest.Format,
			CodeEpoch:           exp.Epoch,
			DefinitionSHA256:    spec.DefinitionSHA256,
			SpecSHA256:          spec.SpecSHA256,
			DesiredEnableState:  spec.DesiredEnableState,
			LegacyAllowedStates: spec.LegacyAllowedStates,
			RetainedRevision:    0,
			RetainedSHA256:      retained,
		})
	}
	return events, nil
}

// TestGuardAdmissionInventoryStaysPrunedAndBounded verifies that classifying and verifying
// Community->Business inventory histories on the full epoch-52 Business graph stays pruned,
// fast (< 2 s), and memory-bounded (< 16 MiB) instead of expanding every DAG lineage.
func TestGuardAdmissionInventoryStaysPrunedAndBounded(t *testing.T) {
	manifest, graph := guardAdmissionBusinessGraph(t)
	commNode, ok := graph.node(-manifest.CodeEpoch)
	if !ok {
		t.Fatalf("missing Community predecessor -%d in Business graph", manifest.CodeEpoch)
	}
	bizNode, ok := graph.node(manifest.CodeEpoch)
	if !ok {
		t.Fatalf("missing current Business node %d in graph", manifest.CodeEpoch)
	}
	commToBiz, err := guardAdmissionEdge(graph, -manifest.CodeEpoch, manifest.CodeEpoch)
	if err != nil {
		t.Fatalf("guardAdmissionEdge(-%d -> %d): %v", manifest.CodeEpoch, manifest.CodeEpoch, err)
	}

	predecessorLineage := guardEditionLineage{Nodes: []guardEditionNode{commNode}}
	transitionedLineage := predecessorLineage.extend(bizNode, commToBiz)

	// Multi-hop Community ancestor -> Community 52 -> Business 52.
	commParents := guardAdmissionParentEpochs(graph, -manifest.CodeEpoch)
	if len(commParents) == 0 {
		t.Fatalf("expected at least one Community parent for -%d", manifest.CodeEpoch)
	}
	ancestorEpoch := commParents[0]
	ancestorNode, ok := graph.node(ancestorEpoch)
	if !ok {
		t.Fatalf("missing Community ancestor %d", ancestorEpoch)
	}
	ancToComm, err := guardAdmissionEdge(graph, ancestorEpoch, -manifest.CodeEpoch)
	if err != nil {
		t.Fatalf("guardAdmissionEdge(%d -> -%d): %v", ancestorEpoch, manifest.CodeEpoch, err)
	}
	multiHopLineage := guardEditionLineage{Nodes: []guardEditionNode{ancestorNode}}.
		extend(commNode, ancToComm).
		extend(bizNode, commToBiz)

	cases := []struct {
		name      string
		lineage   guardEditionLineage
		wantState guardEditionInventoryState
		wantPath  guardEditionPath
		verifyEnd bool
	}{
		{
			name:      "pre-transition Community 52",
			lineage:   predecessorLineage,
			wantState: guardEditionInventoryPredecessor,
			wantPath:  predecessorLineage.path(),
		},
		{
			name:      "post-transition Community 52 to Business 52",
			lineage:   transitionedLineage,
			wantState: guardEditionInventoryMixed,
			wantPath:  transitionedLineage.path(),
			verifyEnd: true,
		},
		{
			name:      "multi-hop ancestor to Community 52 to Business 52",
			lineage:   multiHopLineage,
			wantState: guardEditionInventoryMixed,
			wantPath:  multiHopLineage.path(),
			verifyEnd: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expected := guardAdmissionActivations(tc.lineage)
			events, err := guardInventoryEventsForExpectations(manifest, expected)
			if err != nil {
				t.Fatal(err)
			}
			db, dia := guardEmptyEditionSQLiteDB(t)
			tx, err := db.BeginTx(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := appendInventoryEvents(context.Background(), tx, dia, events); err != nil {
				_ = tx.Rollback()
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}

			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			started := time.Now()

			sel, cerr := guardAdmissionClassifyInventory(context.Background(), db, dia, manifest, tc.wantPath)
			elapsed := time.Since(started)
			runtime.ReadMemStats(&after)

			if cerr != nil {
				t.Fatalf("guardAdmissionClassifyInventory: %v", cerr)
			}
			if sel.State != tc.wantState || sel.Path != tc.wantPath {
				t.Fatalf("selection = (%s, %s), want (%s, %s)", sel.State, sel.Path, tc.wantState, tc.wantPath)
			}
			allocated := after.TotalAlloc - before.TotalAlloc
			if allocated > 16<<20 {
				t.Fatalf("guardAdmissionClassifyInventory allocated %d bytes (> 16 MiB) in %s", allocated, elapsed)
			}
			if elapsed > 2*time.Second {
				t.Fatalf("guardAdmissionClassifyInventory took %s (> 2s)", elapsed)
			}

			if tc.verifyEnd {
				runtime.GC()
				runtime.ReadMemStats(&before)
				started = time.Now()
				if err := guardAdmissionVerifyActivations(manifest, events); err != nil {
					t.Fatalf("guardAdmissionVerifyActivations: %v", err)
				}
				elapsed = time.Since(started)
				runtime.ReadMemStats(&after)
				allocated = after.TotalAlloc - before.TotalAlloc
				if allocated > 16<<20 {
					t.Fatalf("guardAdmissionVerifyActivations allocated %d bytes (> 16 MiB) in %s", allocated, elapsed)
				}
				if elapsed > 2*time.Second {
					t.Fatalf("guardAdmissionVerifyActivations took %s (> 2s)", elapsed)
				}
			}

			// Mismatched receipt path must still be refused with ErrGuardManifestNoEdge.
			wrongPath := guardEditionPath("52")
			if _, merr := guardAdmissionClassifyInventory(context.Background(), db, dia, manifest, wrongPath); !errors.Is(merr, ErrGuardManifestNoEdge) {
				t.Fatalf("mismatched path err = %v, want ErrGuardManifestNoEdge", merr)
			}
		})
	}

	t.Run("invalid inventory still refuses promptly with ErrGuardInventoryUnsupported", func(t *testing.T) {
		expected := guardAdmissionActivations(transitionedLineage)
		events, err := guardInventoryEventsForExpectations(manifest, expected)
		if err != nil {
			t.Fatal(err)
		}
		// Corrupt the final event's spec digest so no lineage matches.
		events[len(events)-1].SpecSHA256[0] ^= 0xff

		started := time.Now()
		err = guardAdmissionVerifyActivations(manifest, events)
		elapsed := time.Since(started)
		if !errors.Is(err, ErrGuardInventoryUnsupported) {
			t.Fatalf("corrupted inventory err = %v, want ErrGuardInventoryUnsupported", err)
		}
		if elapsed > 2*time.Second {
			t.Fatalf("corrupted inventory refusal took %s (> 2s)", elapsed)
		}
	})
}

func TestGuardCompiledLineageForPathRejectsNonCanonicalSpellings(t *testing.T) {
	census := loadPublicReleaseCensus(t)
	commManifest, err := buildGuardManifest(census.ProductCensus)
	if err != nil {
		t.Fatal(err)
	}
	commGraph, err := guardEditionGraphFor(commManifest)
	if err != nil {
		t.Fatal(err)
	}
	bizManifest, bizGraph := guardAdmissionBusinessGraph(t)

	check := func(name string, g guardEditionGraph, admission bool, canonical guardEditionPath) {
		t.Helper()
		lin, found, err := guardCompiledLineageForPath(g, canonical, admission)
		if err != nil || !found || lin.path() != canonical {
			t.Fatalf("%s: canonical path %q -> found=%t path=%q err=%v", name, canonical, found, lin.path(), err)
		}
		parts := strings.Split(string(canonical), ">")
		var bad []string
		// Leading zero on first positive epoch, leading '+', leading/trailing whitespace.
		for i, p := range parts {
			if strings.HasPrefix(p, "-") {
				alt := append([]string(nil), parts...)
				alt[i] = "-0" + strings.TrimPrefix(p, "-")
				bad = append(bad, strings.Join(alt, ">"))
			} else {
				altZero := append([]string(nil), parts...)
				altZero[i] = "0" + p
				bad = append(bad, strings.Join(altZero, ">"))
				altPlus := append([]string(nil), parts...)
				altPlus[i] = "+" + p
				bad = append(bad, strings.Join(altPlus, ">"))
			}
		}
		bad = append(bad, " "+string(canonical), string(canonical)+" ", string(canonical)+">")
		for _, spelling := range bad {
			if got, ok, gerr := guardCompiledLineageForPath(g, guardEditionPath(spelling), admission); gerr != nil || ok {
				t.Fatalf("%s: non-canonical spelling %q was accepted as %q (err=%v)", name, spelling, got.path(), gerr)
			}
		}
	}

	commLineages, err := commGraph.lineagesEndingAt(commManifest.CodeEpoch)
	if err != nil {
		t.Fatal(err)
	}
	for _, lin := range commLineages {
		check("community", commGraph, false, lin.path())
	}

	// Representative Business admission paths (positive and negative Community ancestor hops).
	check("business-fresh", bizGraph, true, guardEditionPath(strconv.FormatInt(bizManifest.CodeEpoch, 10)))
	check("business-swap", bizGraph, true, guardEditionPath(fmt.Sprintf("-%d>%d", bizManifest.CodeEpoch, bizManifest.CodeEpoch)))
	if parents := guardAdmissionParentEpochs(bizGraph, -bizManifest.CodeEpoch); len(parents) > 0 {
		check("business-multihop", bizGraph, true, guardEditionPath(fmt.Sprintf("%d>-%d>%d", parents[0], bizManifest.CodeEpoch, bizManifest.CodeEpoch)))
	}
}

func TestGuardInventoryMatcherMatchesEnumeratedOracle(t *testing.T) {
	mutateEvents := func(rng *rand.Rand, src []inventoryEvent, pool []inventoryEvent) []inventoryEvent {
		ev := slices.Clone(src)
		if len(ev) == 0 {
			if len(pool) > 0 {
				x := pool[rng.IntN(len(pool))]
				x.EventOrdinal = 1
				return []inventoryEvent{x}
			}
			return nil
		}
		switch rng.IntN(13) {
		case 0: // drop one
			idx := rng.IntN(len(ev))
			ev = append(ev[:idx], ev[idx+1:]...)
			for i := range ev {
				ev[i].EventOrdinal = int64(i + 1)
			}
		case 1: // append from pool
			x := pool[rng.IntN(len(pool))]
			x.EventOrdinal = int64(len(ev) + 1)
			ev = append(ev, x)
		case 2: // duplicate one
			idx := rng.IntN(len(ev))
			ev = append(ev[:idx+1], ev[idx:]...)
			for i := range ev {
				ev[i].EventOrdinal = int64(i + 1)
			}
		case 3: // swap two
			if len(ev) >= 2 {
				a, b := rng.IntN(len(ev)), rng.IntN(len(ev))
				ev[a], ev[b] = ev[b], ev[a]
				for i := range ev {
					ev[i].EventOrdinal = int64(i + 1)
				}
			}
		case 4: // truncate
			ev = ev[:rng.IntN(len(ev))]
		case 5: // corrupt ordinal
			ev[rng.IntN(len(ev))].EventOrdinal += 1
		case 6: // corrupt epoch
			ev[rng.IntN(len(ev))].CodeEpoch += 1
		case 7: // corrupt spec digest
			ev[rng.IntN(len(ev))].SpecSHA256[0] ^= 0xff
		case 8: // corrupt definition digest
			ev[rng.IntN(len(ev))].DefinitionSHA256[0] ^= 0xff
		case 9: // corrupt producer
			ev[rng.IntN(len(ev))].Producer += "-mutated"
		case 10: // corrupt desired enable state
			ev[rng.IntN(len(ev))].DesiredEnableState = "D"
		case 11: // corrupt legacy allowed states
			idx := rng.IntN(len(ev))
			ev[idx].LegacyAllowedStates = append(slices.Clone(ev[idx].LegacyAllowedStates), "X")
		case 12: // replace one entry from pool keeping ordinal
			idx := rng.IntN(len(ev))
			ord := ev[idx].EventOrdinal
			ev[idx] = pool[rng.IntN(len(pool))]
			ev[idx].EventOrdinal = ord
		}
		return ev
	}

	pathsOf := func(ls []guardEditionLineage) []guardEditionPath {
		out := make([]guardEditionPath, len(ls))
		for i, l := range ls {
			out[i] = l.path()
		}
		return out
	}

	runGraph := func(t *testing.T, name string, manifest guardManifest, graph guardEditionGraph, admission bool, targets []int64, sampleCap, mutations int) {
		t.Helper()
		rng := rand.New(rand.NewPCG(0x57344132, uint64(len(name))))
		admMemo := make(map[int64][]guardEditionLineage)
		for _, target := range targets {
			var (
				all []guardEditionLineage
				err error
			)
			if admission {
				all, err = guardAdmissionLineagesOracle(graph, target, admMemo)
			} else {
				all, err = graph.lineagesEndingAt(target)
			}
			if err != nil {
				t.Fatalf("%s target %d oracle: %v", name, target, err)
			}
			// Index expectations by event count so the oracle checks every candidate of matching length.
			type entry struct {
				lineage guardEditionLineage
				exp     []guardActivationExpectation
			}
			byLen := make(map[int][]entry)
			var pool []inventoryEvent
			for _, lin := range all {
				var exp []guardActivationExpectation
				if admission {
					exp = guardAdmissionActivations(lin)
				} else {
					exp = guardActivationExpectationsForLineage(lin)
				}
				byLen[len(exp)] = append(byLen[len(exp)], entry{lineage: lin, exp: exp})
				if len(pool) < 256 {
					evs, eerr := guardInventoryEventsForExpectations(manifest, exp)
					if eerr != nil {
						t.Fatal(eerr)
					}
					pool = append(pool, evs...)
				}
			}

			oracleMatch := func(evs []inventoryEvent) []guardEditionPath {
				var matched []guardEditionPath
				for _, cand := range byLen[len(evs)] {
					if verifyGuardActivationExpectations(cand.exp, evs) == nil {
						matched = append(matched, cand.lineage.path())
					}
				}
				return matched
			}

			compare := func(label string, evs []inventoryEvent) {
				want := oracleMatch(evs)
				gotLin, merr := newGuardInventoryMatcher(graph, admission, evs).matchEndingAt(target)
				if merr != nil {
					t.Fatalf("%s/%d/%s: matcher err: %v", name, target, label, merr)
				}
				got := pathsOf(gotLin)
				if !slices.Equal(got, want) {
					t.Fatalf("%s/%d/%s: matcher paths = %v, oracle = %v", name, target, label, got, want)
				}
			}

			// Edge cases: empty and single-element inputs.
			compare("empty", nil)
			if len(pool) > 0 {
				single := pool[0]
				single.EventOrdinal = 1
				compare("single", []inventoryEvent{single})
			}

			// Positive lineages (all when small, deterministic sample across all indices when large).
			indices := make([]int, 0, min(len(all), sampleCap))
			if len(all) <= sampleCap {
				for i := range all {
					indices = append(indices, i)
				}
			} else {
				indices = append(indices, 0, len(all)-1)
				for len(indices) < sampleCap {
					indices = append(indices, rng.IntN(len(all)))
				}
			}
			sampledEvents := make([][]inventoryEvent, 0, len(indices))
			for _, idx := range indices {
				lin := all[idx]
				var exp []guardActivationExpectation
				if admission {
					exp = guardAdmissionActivations(lin)
				} else {
					exp = guardActivationExpectationsForLineage(lin)
				}
				evs, eerr := guardInventoryEventsForExpectations(manifest, exp)
				if eerr != nil {
					t.Fatal(eerr)
				}
				sampledEvents = append(sampledEvents, evs)
				compare("lineage-"+string(lin.path()), evs)

				// Exact path resolution round-trip against the oracle lineage.
				resolved, found, rerr := guardCompiledLineageForPath(graph, lin.path(), admission)
				if rerr != nil || !found || resolved.path() != lin.path() {
					t.Fatalf("%s/%d: guardCompiledLineageForPath(%q) = (found=%t, %q, %v)", name, target, lin.path(), found, resolved.path(), rerr)
				}
			}

			// Mutated inputs (single and double mutations).
			for i := range mutations {
				base := sampledEvents[rng.IntN(len(sampledEvents))]
				mut := mutateEvents(rng, base, pool)
				if i%4 == 0 {
					mut = mutateEvents(rng, mut, pool)
				}
				compare(fmt.Sprintf("mut-%d", i), mut)
			}
		}
	}

	// 1. Published Community census graph (10 nodes, 49 lineages).
	census := loadPublicReleaseCensus(t)
	pubManifest, err := buildGuardManifest(census.ProductCensus)
	if err != nil {
		t.Fatal(err)
	}
	pubGraph, err := guardEditionGraphFor(pubManifest)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("community-published", func(t *testing.T) {
		runGraph(t, "community-published", pubManifest, pubGraph, false, []int64{pubManifest.CodeEpoch}, 100, 250)
	})

	// 2. Full Community census graph (52 nodes, 4,373 lineages).
	fullTables := append([]string(nil), census.ProductCensus...)
	fullTables = append(fullTables, guardAccessEvidenceTables[:]...)
	fullTables = append(fullTables, "evals_comparison", "gitpublish_observation", "skills_revision")
	fullManifest, err := buildGuardManifest(fullTables)
	if err != nil {
		t.Fatal(err)
	}
	fullGraph, err := guardEditionGraphFor(fullManifest)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("community-full", func(t *testing.T) {
		runGraph(t, "community-full", fullManifest, fullGraph, false, []int64{fullManifest.CodeEpoch}, 120, 250)
	})

	// 3. Business epoch-52 admission graph (104 nodes, multiple targets).
	bizManifest, bizGraph := guardAdmissionBusinessGraph(t)
	t.Run("business-admission", func(t *testing.T) {
		runGraph(t, "business-admission", bizManifest, bizGraph, true, []int64{bizManifest.CodeEpoch, -bizManifest.CodeEpoch, 28, 40, 46, 49, 51}, 60, 120)
	})
}
