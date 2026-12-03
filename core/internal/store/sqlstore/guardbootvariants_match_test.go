// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"runtime"
	"testing"
)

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
