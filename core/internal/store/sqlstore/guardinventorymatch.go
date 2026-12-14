// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// guardInventoryMatchKey memoizes backwards inventory lineage matching by (node epoch, prefix length).
type guardInventoryMatchKey struct {
	epoch int64
	end   int
}

// guardInventoryLineageMatcher finds EVERY compiled lineage ending at a target node whose
// activation expectations match the observed inventory events positionally. Walking backwards
// from (epoch, len(activations)) prunes any edge whose suffix does not match the tail of
// activations in O(1), avoiding combinatorial expansion of the full edition DAG while
// returning the exact same match set (including any ambiguity where >1 lineage matches).
type guardInventoryLineageMatcher struct {
	graph       guardEditionGraph
	admission   bool
	activations []inventoryEvent
	ordinalsOK  bool
	edges       map[[2]int64]guardManifestEdge
	memo        map[guardInventoryMatchKey][]guardEditionLineage
}

func newGuardInventoryMatcher(g guardEditionGraph, admission bool, activations []inventoryEvent) *guardInventoryLineageMatcher {
	ordinalsOK := true
	for i := range activations {
		if activations[i].EventOrdinal != int64(i+1) {
			ordinalsOK = false
			break
		}
	}
	return &guardInventoryLineageMatcher{
		graph:       g,
		admission:   admission,
		activations: activations,
		ordinalsOK:  ordinalsOK,
		edges:       make(map[[2]int64]guardManifestEdge),
		memo:        make(map[guardInventoryMatchKey][]guardEditionLineage),
	}
}

func (m *guardInventoryLineageMatcher) parentEpochs(epoch int64) []int64 {
	if m.admission {
		return guardAdmissionParentEpochs(m.graph, epoch)
	}
	return m.graph.parentEpochs(epoch)
}

func (m *guardInventoryLineageMatcher) edge(from, to int64) (guardManifestEdge, error) {
	key := [2]int64{from, to}
	if e, ok := m.edges[key]; ok {
		return e, nil
	}
	var (
		e   guardManifestEdge
		err error
	)
	if m.admission {
		e, err = guardAdmissionEdge(m.graph, from, to)
	} else {
		e, err = m.graph.edge(from, to)
	}
	if err != nil {
		return guardManifestEdge{}, err
	}
	m.edges[key] = e
	return e, nil
}

func guardActivationEventMatches(ev inventoryEvent, spec guardSpec, epoch int64) bool {
	return ev.Key == spec.Key &&
		ev.SpecSHA256 == spec.SpecSHA256 &&
		ev.DefinitionSHA256 == spec.DefinitionSHA256 &&
		ev.DesiredEnableState == spec.DesiredEnableState &&
		ev.Producer == spec.Producer &&
		ev.CodeEpoch == epoch &&
		equalStringSlices(ev.LegacyAllowedStates, spec.LegacyAllowedStates)
}

func guardEdgeMatchesSuffix(activations []inventoryEvent, start int, edge guardManifestEdge) bool {
	pos := start
	for _, spec := range edge.Additions {
		if !guardActivationEventMatches(activations[pos], spec, edge.To.CodeEpoch) {
			return false
		}
		pos++
	}
	for _, reshape := range edge.Reshapes {
		if !guardActivationEventMatches(activations[pos], reshape.To, edge.To.CodeEpoch) {
			return false
		}
		pos++
	}
	return true
}

func (m *guardInventoryLineageMatcher) matchEndingAt(epoch int64) ([]guardEditionLineage, error) {
	if _, ok := m.graph.node(epoch); !ok {
		return nil, fmt.Errorf("%w: edition %d is not in this graph", ErrGuardManifestNoEdge, epoch)
	}
	if !m.ordinalsOK {
		return nil, nil
	}
	return m.match(epoch, len(m.activations))
}

func (m *guardInventoryLineageMatcher) match(epoch int64, end int) ([]guardEditionLineage, error) {
	key := guardInventoryMatchKey{epoch: epoch, end: end}
	if cached, ok := m.memo[key]; ok {
		return cached, nil
	}
	node, ok := m.graph.node(epoch)
	if !ok {
		return nil, fmt.Errorf("%w: edition %d is not in this graph", ErrGuardManifestNoEdge, epoch)
	}

	var out []guardEditionLineage

	// Trivial one-node lineage starting directly at this node.
	if len(node.Manifest.Specs) == end {
		startEpoch := node.Epoch
		if m.admission {
			startEpoch = node.Manifest.CodeEpoch
		}
		allMatch := true
		for i, spec := range node.Manifest.Specs {
			if !guardActivationEventMatches(m.activations[i], spec, startEpoch) {
				allMatch = false
				break
			}
		}
		if allMatch {
			out = append(out, guardEditionLineage{Nodes: []guardEditionNode{node}})
		}
	}

	// Non-trivial lineages crossing a compiled parent edge into this node.
	for _, parent := range m.parentEpochs(epoch) {
		edge, err := m.edge(parent, epoch)
		if err != nil {
			return nil, err
		}
		edgeLen := len(edge.Additions) + len(edge.Reshapes)
		if edgeLen > end {
			continue
		}
		if !guardEdgeMatchesSuffix(m.activations, end-edgeLen, edge) {
			continue
		}
		prefixes, err := m.match(parent, end-edgeLen)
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
	m.memo[key] = out
	return out, nil
}

// guardCompiledLineageForPath resolves a single compiled lineage directly from its
// ">"-delimited path in O(len(path)), without enumerating the rest of the DAG.
func guardCompiledLineageForPath(g guardEditionGraph, path guardEditionPath, admission bool) (guardEditionLineage, bool, error) {
	if path == "" {
		return guardEditionLineage{}, false, nil
	}
	parts := strings.Split(string(path), ">")
	epochs := make([]int64, len(parts))
	for i, part := range parts {
		v, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return guardEditionLineage{}, false, nil
		}
		epochs[i] = v
	}
	first, ok := g.node(epochs[0])
	if !ok {
		return guardEditionLineage{}, false, nil
	}
	lineage := guardEditionLineage{Nodes: []guardEditionNode{first}}
	for i := 1; i < len(epochs); i++ {
		from, to := epochs[i-1], epochs[i]
		var parents []int64
		if admission {
			parents = guardAdmissionParentEpochs(g, to)
		} else {
			parents = g.parentEpochs(to)
		}
		if !slices.Contains(parents, from) {
			return guardEditionLineage{}, false, nil
		}
		toNode, ok := g.node(to)
		if !ok {
			return guardEditionLineage{}, false, nil
		}
		var (
			edge guardManifestEdge
			err  error
		)
		if admission {
			edge, err = guardAdmissionEdge(g, from, to)
		} else {
			edge, err = g.edge(from, to)
		}
		if err != nil {
			return guardEditionLineage{}, false, err
		}
		lineage = lineage.extend(toNode, edge)
	}
	if lineage.path() != path {
		return guardEditionLineage{}, false, nil
	}
	return lineage, true, nil
}
